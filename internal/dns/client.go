package dns

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"resolvebench/internal/models"

	"github.com/miekg/dns"
)

const (
	ednsUDPSize = 1232 // DNS Flag Day 2020 recommended size (avoids IP fragmentation)
	maxWireBuf  = 4096
)

var (
	wireBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, maxWireBuf)
			return &b
		},
	}
	queryBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 128)
			return &b
		},
	}
	sharedTLSClientCache = tls.NewLRUClientSessionCache(64)
	txCounter            atomic.Uint32
)

func nextTxID() uint16 {
	return uint16(txCounter.Add(1))
}

// EndpointClient executes direct wire-level DNS queries against one resolver endpoint
// with connection/socket reuse and zero per-query net.Resolver allocations.
type EndpointClient struct {
	provider    Provider
	target      string // IP address (or IP:port for mock/custom tests)
	protocol    models.Protocol
	timeout     time.Duration
	addr        string // host:port
	packedCache map[string][]byte
	cacheMu     sync.RWMutex

	mu          sync.Mutex
	udpConn     net.Conn
	dotConn     *dns.Conn
	httpClient  *http.Client
	connectTime time.Duration
	connected   bool
}

func NewEndpointClient(p Provider, target string, proto models.Protocol, timeout time.Duration) *EndpointClient {
	if timeout <= 0 {
		timeout = 1200 * time.Millisecond
	}
	addr := formatDNSAddr(target, proto)
	ec := &EndpointClient{
		provider:    p,
		target:      target,
		protocol:    proto,
		timeout:     timeout,
		addr:        addr,
		packedCache: make(map[string][]byte, 16),
	}
	if proto == models.ProtocolDoH {
		tr := &http.Transport{
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        4,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     30 * time.Second,
			DialContext: (&net.Dialer{
				Timeout:   timeout,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS12,
				ClientSessionCache: sharedTLSClientCache,
			},
		}
		ec.httpClient = &http.Client{
			Transport: tr,
			Timeout:   timeout,
		}
	}
	return ec
}

func formatDNSAddr(target string, proto models.Protocol) string {
	// Preserve explicit host:port (useful for local mock servers & non-standard ports)
	if _, _, err := net.SplitHostPort(target); err == nil {
		return target
	}
	port := "53"
	if proto == models.ProtocolDoT {
		port = "853"
	}
	return net.JoinHostPort(target, port)
}

func (c *EndpointClient) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.udpConn != nil {
		_ = c.udpConn.Close()
		c.udpConn = nil
	}
	if c.dotConn != nil {
		_ = c.dotConn.Close()
		c.dotConn = nil
	}
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
	c.connected = false
}

func (c *EndpointClient) ConnectTime() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connectTime
}

// SupportsProtocol reports whether the provider can be queried over proto.
func SupportsProtocol(p Provider, proto models.Protocol) bool {
	switch proto {
	case models.ProtocolUDP, models.ProtocolTCP:
		return p.PrimaryDNS != ""
	case models.ProtocolDoT:
		return p.DoTHost != "" && p.PrimaryDNS != ""
	case models.ProtocolDoH:
		return p.DoHURL != ""
	default:
		return false
	}
}

func (c *EndpointClient) prepackQuery(domain string, qtype uint16, doFlag bool) ([]byte, error) {
	fqdn := dns.Fqdn(domain)
	key := fmt.Sprintf("%s|%d|%t", fqdn, qtype, doFlag)

	c.cacheMu.RLock()
	if raw, ok := c.packedCache[key]; ok {
		c.cacheMu.RUnlock()
		return raw, nil
	}
	c.cacheMu.RUnlock()

	msg := new(dns.Msg)
	msg.SetQuestion(fqdn, qtype)
	msg.RecursionDesired = true
	msg.SetEdns0(ednsUDPSize, doFlag)

	packed, err := msg.Pack()
	if err != nil {
		return nil, err
	}

	c.cacheMu.Lock()
	c.packedCache[key] = packed
	c.cacheMu.Unlock()
	return packed, nil
}

// Query executes a single wire-level DNS query with exact monotonic RTT measurement
// bracketing only the network exchange (excluding packet packing when cached).
func (c *EndpointClient) Query(ctx context.Context, domain string, qtype uint16, doFlag bool) models.QuerySample {
	sample := models.QuerySample{
		Domain: domain,
		QType:  dns.TypeToString[qtype],
	}
	if ctx.Err() != nil {
		sample.ErrClass = models.ErrCancelled
		sample.ErrorMsg = ctx.Err().Error()
		return sample
	}

	packed, err := c.prepackQuery(domain, qtype, doFlag)
	if err != nil {
		sample.ErrClass = models.ErrDNSError
		sample.ErrorMsg = err.Error()
		return sample
	}

	// Reuse pooled query buffer to avoid per-query heap allocation in hot loops.
	qbufPtr := queryBufPool.Get().(*[]byte)
	qbuf := (*qbufPtr)[:0]
	qbuf = append(qbuf, packed...)
	defer func() {
		*qbufPtr = qbuf[:0]
		queryBufPool.Put(qbufPtr)
	}()
	txid := nextTxID()
	qbuf[0] = byte(txid >> 8)
	qbuf[1] = byte(txid)

	var resp *dns.Msg
	switch c.protocol {
	case models.ProtocolUDP:
		resp, sample.Latency, err = c.queryUDP(ctx, qbuf, txid)
	case models.ProtocolTCP:
		resp, sample.Latency, sample.ConnectTime, err = c.queryTCP(ctx, qbuf, txid)
	case models.ProtocolDoT:
		resp, sample.Latency, sample.ConnectTime, err = c.queryDoT(ctx, qbuf, txid)
	case models.ProtocolDoH:
		resp, sample.Latency, sample.ConnectTime, err = c.queryDoH(ctx, qbuf)
	default:
		err = fmt.Errorf("unsupported protocol: %s", c.protocol)
	}

	if err != nil {
		sample.ErrClass = classifyError(ctx, err)
		sample.ErrorMsg = err.Error()
		return sample
	}

	populateSampleFromMsg(&sample, resp)
	return sample
}

func (c *EndpointClient) queryUDP(ctx context.Context, qbuf []byte, txid uint16) (*dns.Msg, time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.udpConn == nil {
		d := net.Dialer{Timeout: c.timeout}
		conn, err := d.DialContext(ctx, "udp", c.addr)
		if err != nil {
			return nil, 0, err
		}
		c.udpConn = conn
	}

	deadline := time.Now().Add(c.timeout)
	if cd, ok := ctx.Deadline(); ok && cd.Before(deadline) {
		deadline = cd
	}
	if err := c.udpConn.SetDeadline(deadline); err != nil {
		_ = c.udpConn.Close()
		c.udpConn = nil
		return nil, 0, err
	}

	rbufPtr := wireBufPool.Get().(*[]byte)
	defer wireBufPool.Put(rbufPtr)
	rbuf := *rbufPtr

	start := time.Now()
	if _, err := c.udpConn.Write(qbuf); err != nil {
		elapsed := time.Since(start)
		_ = c.udpConn.Close()
		c.udpConn = nil
		return nil, elapsed, err
	}

	for {
		n, err := c.udpConn.Read(rbuf)
		elapsed := time.Since(start)
		if err != nil {
			return nil, elapsed, err
		}
		if n < 12 {
			continue
		}
		// Match transaction ID to ignore stale/late UDP replies.
		rxid := uint16(rbuf[0])<<8 | uint16(rbuf[1])
		if rxid != txid {
			continue
		}
		msg := new(dns.Msg)
		if err := msg.Unpack(rbuf[:n]); err != nil {
			return nil, elapsed, err
		}
		return msg, elapsed, nil
	}
}

func (c *EndpointClient) queryTCP(ctx context.Context, qbuf []byte, txid uint16) (*dns.Msg, time.Duration, time.Duration, error) {
	var msg dns.Msg
	if err := msg.Unpack(qbuf); err != nil {
		return nil, 0, 0, err
	}
	msg.Id = txid

	var connectDur time.Duration
	d := net.Dialer{Timeout: c.timeout}
	cStart := time.Now()
	conn, err := d.DialContext(ctx, "tcp", c.addr)
	connectDur = time.Since(cStart)
	if err != nil {
		return nil, connectDur, connectDur, err
	}
	defer conn.Close()

	dc := &dns.Conn{Conn: conn}
	_ = dc.SetDeadline(time.Now().Add(c.timeout))
	start := time.Now()
	if err := dc.WriteMsg(&msg); err != nil {
		return nil, time.Since(start), connectDur, err
	}
	resp, err := dc.ReadMsg()
	elapsed := time.Since(start)
	if err != nil {
		return nil, elapsed, connectDur, err
	}
	return resp, elapsed, connectDur, nil
}

func (c *EndpointClient) queryDoT(ctx context.Context, qbuf []byte, txid uint16) (*dns.Msg, time.Duration, time.Duration, error) {
	var msg dns.Msg
	if err := msg.Unpack(qbuf); err != nil {
		return nil, 0, 0, err
	}
	msg.Id = txid

	c.mu.Lock()
	defer c.mu.Unlock()

	var connectDur time.Duration
	if c.dotConn == nil {
		tlsCfg := &tls.Config{
			ServerName:         c.provider.DoTHost,
			MinVersion:         tls.VersionTLS12,
			ClientSessionCache: sharedTLSClientCache,
		}
		d := &tls.Dialer{
			NetDialer: &net.Dialer{Timeout: c.timeout, KeepAlive: 30 * time.Second},
			Config:    tlsCfg,
		}
		cStart := time.Now()
		conn, err := d.DialContext(ctx, "tcp", c.addr)
		connectDur = time.Since(cStart)
		if err != nil {
			return nil, connectDur, connectDur, err
		}
		c.dotConn = &dns.Conn{Conn: conn}
		c.connectTime = connectDur
		c.connected = true
	}

	_ = c.dotConn.SetDeadline(time.Now().Add(c.timeout))
	start := time.Now()
	if err := c.dotConn.WriteMsg(&msg); err != nil {
		_ = c.dotConn.Close()
		c.dotConn = nil
		return nil, time.Since(start), connectDur, err
	}
	resp, err := c.dotConn.ReadMsg()
	elapsed := time.Since(start)
	if err != nil {
		_ = c.dotConn.Close()
		c.dotConn = nil
		return nil, elapsed, connectDur, err
	}
	return resp, elapsed, connectDur, nil
}

func (c *EndpointClient) queryDoH(ctx context.Context, qbuf []byte) (*dns.Msg, time.Duration, time.Duration, error) {
	if c.provider.DoHURL == "" {
		return nil, 0, 0, errors.New("provider does not define a DoH URL")
	}

	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.provider.DoHURL, bytes.NewReader(qbuf))
	if err != nil {
		return nil, 0, 0, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	// Track cold TCP+TLS handshake separately from warm HTTP/2 query RTT.
	var connStart time.Time
	var coldConnect time.Duration
	trace := &httptrace.ClientTrace{
		ConnectStart: func(_, _ string) {
			if connStart.IsZero() {
				connStart = time.Now()
			}
		},
		ConnectDone: func(_, _ string, err error) {
			if err == nil && !connStart.IsZero() {
				coldConnect = time.Since(connStart)
			}
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil && !connStart.IsZero() {
				coldConnect = time.Since(connStart)
			}
		},
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))

	start := time.Now()
	httpResp, err := c.httpClient.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		return nil, elapsed, coldConnect, err
	}
	defer httpResp.Body.Close()

	if coldConnect > 0 {
		c.mu.Lock()
		if c.connectTime == 0 {
			c.connectTime = coldConnect
		}
		c.mu.Unlock()
	}

	if httpResp.StatusCode != http.StatusOK {
		return nil, elapsed, coldConnect, fmt.Errorf("DoH HTTP status %d", httpResp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(httpResp.Body, 65535))
	if err != nil {
		return nil, elapsed, coldConnect, err
	}
	msg := new(dns.Msg)
	if err := msg.Unpack(body); err != nil {
		return nil, elapsed, coldConnect, err
	}
	return msg, elapsed, coldConnect, nil
}

// QueryChaosTXT sends a CHAOS-class TXT query (e.g. id.server.) to fingerprint a resolver.
func (c *EndpointClient) QueryChaosTXT(ctx context.Context, name string) (models.QuerySample, []string) {
	sample := models.QuerySample{Domain: name, QType: "CH TXT"}
	if ctx.Err() != nil {
		sample.ErrClass = models.ErrCancelled
		return sample, nil
	}
	msg := new(dns.Msg)
	msg.Id = nextTxID()
	msg.RecursionDesired = false
	msg.Question = []dns.Question{{
		Name:   dns.Fqdn(name),
		Qtype:  dns.TypeTXT,
		Qclass: dns.ClassCHAOS,
	}}
	qbuf, err := msg.Pack()
	if err != nil {
		sample.ErrClass = models.ErrDNSError
		return sample, nil
	}
	var resp *dns.Msg
	switch c.protocol {
	case models.ProtocolUDP:
		resp, sample.Latency, err = c.queryUDP(ctx, qbuf, msg.Id)
	case models.ProtocolTCP:
		resp, sample.Latency, sample.ConnectTime, err = c.queryTCP(ctx, qbuf, msg.Id)
	default:
		return sample, nil
	}
	if err != nil {
		sample.ErrClass = classifyError(ctx, err)
		return sample, nil
	}
	populateSampleFromMsg(&sample, resp)
	var out []string
	for _, rr := range resp.Answer {
		if t, ok := rr.(*dns.TXT); ok {
			out = append(out, strings.Join(t.Txt, ""))
		}
	}
	return sample, out
}

func populateSampleFromMsg(s *models.QuerySample, resp *dns.Msg) {
	if resp == nil {
		s.ErrClass = models.ErrDNSError
		s.ErrorMsg = "empty DNS response"
		return
	}
	s.Rcode = resp.Rcode
	s.RcodeName = dns.RcodeToString[resp.Rcode]
	if s.RcodeName == "" {
		s.RcodeName = fmt.Sprintf("RCODE_%d", resp.Rcode)
	}
	s.Truncated = resp.Truncated
	s.ADFlag = resp.AuthenticatedData
	s.AnswerCount = len(resp.Answer)

	var minTTL uint32
	for i, rr := range resp.Answer {
		ttl := rr.Header().Ttl
		if i == 0 || ttl < minTTL {
			minTTL = ttl
		}
		switch v := rr.(type) {
		case *dns.A:
			s.AnswerIPs = append(s.AnswerIPs, v.A.String())
		case *dns.AAAA:
			s.AnswerIPs = append(s.AnswerIPs, v.AAAA.String())
		}
	}
	s.MinTTL = minTTL

	if resp.Rcode == dns.RcodeSuccess {
		s.OK = true
	} else {
		s.OK = false
		s.ErrClass = models.ErrDNSError
		s.ErrorMsg = s.RcodeName
	}
}

func classifyError(ctx context.Context, err error) models.ErrorClass {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return models.ErrCancelled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return models.ErrTimeout
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return models.ErrTimeout
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "connection refused"):
		return models.ErrConnRefused
	case strings.Contains(msg, "tls") || strings.Contains(msg, "x509") || strings.Contains(msg, "certificate"):
		return models.ErrTLS
	case strings.Contains(msg, "doh http status"):
		return models.ErrHTTP
	case strings.Contains(msg, "unreachable"):
		return models.ErrNetwork
	default:
		return models.ErrNetwork
	}
}
