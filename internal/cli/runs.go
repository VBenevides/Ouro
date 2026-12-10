package cli

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"

	qualityplan "github.com/VBenevides/Ouro/internal/quality"
)

func runRuns(args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] != "group" {
		_, _ = fmt.Fprintln(errOut, "ouro runs: use `ouro runs group`")
		return 2
	}
	flags := flag.NewFlagSet("runs group", flag.ContinueOnError)
	flags.SetOutput(errOut)
	root := flags.String("root", projectRoot(), projectRootHelp)
	size := flags.Int("size", 10, "runs in each group folder")
	keep := flags.Int("keep", 2, "newest runs that stay at the root")
	dryRun := flags.Bool("dry-run", false, "list the moves without changing files")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(errOut, "ouro runs group: unexpected argument %q\n", flags.Arg(0))
		return 2
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "ouro runs group: %v\n", err)
		return 1
	}
	if *size < 1 || *keep < 0 {
		_, _ = fmt.Fprintln(errOut, "ouro runs group: --size must be at least 1 and --keep must not be negative")
		return 2
	}
	plan, err := qualityplan.GroupRuns(abs, qualityplan.RunGroupOptions{Size: *size, Keep: *keep, DryRun: *dryRun})
	for _, move := range plan.Moves {
		verb := "move"
		if *dryRun {
			verb = "would move"
		}
		_, _ = fmt.Fprintf(out, "%s %s -> %s\n", verb, move.From, move.To)
	}
	for _, skipped := range plan.Skipped {
		_, _ = fmt.Fprintf(out, "skip %s\n", skipped)
	}
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "ouro runs group: %v\n", err)
		return 1
	}
	if len(plan.Moves) == 0 {
		_, _ = fmt.Fprintln(out, "no runs to group")
	}
	return 0
}
