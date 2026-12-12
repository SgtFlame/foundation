package cmd

import (
	"fmt"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/spf13/cobra"
)

// assignmentsCmd groups the Assignments app's operator commands (forge 49).
var assignmentsCmd = &cobra.Command{
	Use:   "assignments",
	Short: "Lasting work given to agents",
}

var workerQueues []string

// assignmentsWorkerCmd runs a worker for placed assignments (forge 49i-1):
// serve as a jobs worker taking only the named queues, such as a placed
// child's placed-<id>, beside the processes that run everything else. It
// reaches the deployment over NATS (--nats-url, --nats-creds) and its
// databases (--db, --app-db), keeping none of its own; it listens only on
// a loopback port of the system's choosing unless --addr says otherwise.
// This file's init runs after serve.go's, so serve's flags exist.
var assignmentsWorkerCmd = &cobra.Command{
	Use:   "worker --queue <queue>",
	Short: "Run a placed assignment's turns: a jobs worker taking only its queue",
	Long: "Runs serve as a jobs worker that takes only the named queues' jobs, such as placed-<id> for a sub-assignment spawned with placement container. " +
		"Give it the deployment's --nats-url, --nats-creds and databases; the other processes keep dispatching, triggers and every other queue.",
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(workerQueues) == 0 {
			return fmt.Errorf("--queue names the queue to take, such as placed-<assignment>")
		}
		for _, q := range workerQueues {
			if q == "" || strings.ContainsAny(q, ". *>") {
				return fmt.Errorf("%q is not a queue name", q)
			}
			if !jobs.Placed(q) {
				return fmt.Errorf("%q is not a placed queue (%s…): a worker takes only placed queues, which the other processes leave to it", q, jobs.PlacedPrefix)
			}
		}
		serveJobQueues = workerQueues
		if !cmd.Flags().Changed("addr") {
			serveAddr = "127.0.0.1:0"
		}
		return serveCmd.RunE(cmd, args)
	},
}

func init() {
	assignmentsWorkerCmd.Flags().AddFlagSet(serveCmd.Flags())
	assignmentsWorkerCmd.Flags().StringSliceVar(&workerQueues, "queue", nil, "the placed queue(s) to take, such as placed-asg42-k1")
	assignmentsCmd.AddCommand(assignmentsWorkerCmd)
	rootCmd.AddCommand(assignmentsCmd)
}
