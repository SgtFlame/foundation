package cmd

import (
	"github.com/SgtFlame/foundation/backend/features/infra/infracli"
	"github.com/spf13/cobra"
)

// infraCmd groups the operator's commands for Infrastructure as Code
// (forge iteration 22, documentation/Infrastructure.md).
var infraCmd = &cobra.Command{
	Use:   "infra",
	Short: "Infrastructure as Code",
}

func init() {
	infraCmd.AddCommand(infracli.ImportCommand("import <dir>"))
	infraCmd.AddCommand(infracli.ConnectCommand("connect"))
	infraCmd.AddCommand(infracli.DeployCommand("deploy"))
	infraCmd.AddCommand(infracli.AdoptCommand("adopt"))
	infraCmd.AddCommand(infracli.ExportCommand("export <dir>"))
	infraCmd.AddCommand(infracli.PutCommand("put"))
	infraCmd.AddCommand(infracli.RunCommand("run"))
	infraCmd.AddCommand(infracli.ContactsCommand("contacts"))      // forge 72d-2
	infraCmd.AddCommand(infracli.MailSenderCommand("mail-sender")) // forge 23k-1
	infraCmd.AddCommand(infracli.MailServerCommand("mail-server")) // forge 23h-5
	rootCmd.AddCommand(infraCmd)
}
