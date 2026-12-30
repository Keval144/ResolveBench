package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"resolvebench/internal/dns"

	"github.com/spf13/cobra"
)

var listDNSJSON bool

var listDNSCmd = &cobra.Command{
	Use:   "list-dns",
	Short: "List available DNS providers",
	Long: `Display all built-in DNS providers that ResolveBench can benchmark, including
default suite entries, optional filtering/ECS variants, IPv4 endpoints, and
DoT/DoH support.

Note:
  Read-only & offline — makes no network requests.`,
	Example: `  resolvebench list-dns
  resolvebench list-dns --json
  resolvebench list-dns --json | jq '.[].id'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if listDNSJSON {
			data, err := json.MarshalIndent(dns.Providers, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(data))
			return nil
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "ID\tProvider\tPrimary\tSecondary\tECS\tDoT/DoH\tDefault\tUse Case")
		fmt.Fprintln(w, "--\t--------\t-------\t---------\t---\t-------\t-------\t--------")
		for _, p := range dns.Providers {
			enc := ""
			if p.DoTHost != "" && p.DoHURL != "" {
				enc = "DoT+DoH"
			} else if p.DoHURL != "" {
				enc = "DoH"
			} else if p.DoTHost != "" {
				enc = "DoT"
			} else {
				enc = "-"
			}
			def := "no"
			if p.Default {
				def = "yes"
			}
			sec := p.SecondaryDNS
			if sec == "" {
				sec = "-"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				p.ID, p.Name, p.PrimaryDNS, sec, p.SupportsECS, enc, def, p.UseCase)
		}
		return w.Flush()
	},
}

func init() {
	listDNSCmd.Flags().BoolVar(&listDNSJSON, "json", false, "Output provider catalog as JSON")
}
