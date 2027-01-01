package scaffold

import (
	"context"
	"fmt"
	"os/exec"
)

func runPostSetup(ctx context.Context, opts Options, res *Result) {
	runStep := func(label, bin string, dir string, args ...string) {
		path, err := exec.LookPath(bin)
		if err != nil {
			msg := fmt.Sprintf("%s skipped (%q not found in PATH)", label, bin)
			res.Warnings = append(res.Warnings, msg)
			_, _ = fmt.Fprintf(opts.Stderr, "  ! %s\n", msg)
			return
		}

		_, _ = fmt.Fprintf(opts.Stdout, "  -> %s...\n", label)
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir = dir
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			msg := fmt.Sprintf("%s failed: %v", label, runErr)
			if len(out) > 0 {
				msg = fmt.Sprintf("%s\n%s", msg, string(out))
			}
			res.Warnings = append(res.Warnings, msg)
			_, _ = fmt.Fprintf(opts.Stderr, "  ! %s\n", msg)
			return
		}
		res.StepsRun = append(res.StepsRun, label)
	}

	runStep("git init", "git", opts.TargetDir, "init")
	runStep("go mod tidy", "go", opts.TargetDir, "mod", "tidy")

	if opts.Frontend == FrontendSvelte {
		runStep("pnpm --dir web install", "pnpm", opts.TargetDir, "--dir", "web", "install")
	}
}
