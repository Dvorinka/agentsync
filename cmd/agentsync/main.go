package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Dvorinka/agentsync/internal"
)

// version is stamped at build time via -ldflags "-X main.version=v0.1.0".
var version = "dev"

const usage = `agentsync — agent harness, skill, memory, and repo hygiene CLI

Usage:
  agentsync doctor     [--json] [--strict] [--home DIR] [--skills-dir DIR]
                       [--memory-dir DIR] [--bin-dir DIR]
  agentsync check      [--manifest PATH] [--json] [--strict]
  agentsync apply      [--manifest PATH] [--dry-run] [--json]
  agentsync repo       [--root DIR] [--fix] [--json]
  agentsync threads    [--db PATH] [--days N] [--stall-minutes N] [--watch D] [--json]
  agentsync mcp-proxy  --upstream URL --allow TOOL[,TOOL...]
                       [--header-env KEY=ENV]... [--header-file KEY=PATH]...
  agentsync version    [--json]
  agentsync completion <bash|zsh|fish>

Exit codes: 0 ok · 1 warnings (--strict) · 2 failures · 5 usage/operational error
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 5
	}
	switch args[0] {
	case "version", "--version", "-v":
		fs := flag.NewFlagSet("version", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "structured JSON output")
		if code, ok := parseFlags(fs, args[1:]); !ok {
			return code
		}
		if *asJSON {
			_ = internal.WriteJSON(os.Stdout, map[string]string{"version": version})
		} else {
			fmt.Println("agentsync", version)
		}
		return 0
	case "help", "--help", "-h":
		fmt.Print(usage)
		return 0
	case "completion":
		if len(args) < 2 {
			fmt.Fprint(os.Stderr, usage)
			return 5
		}
		if args[1] == "--help" || args[1] == "-h" {
			fmt.Print(usage)
			return 0
		}
		script, err := internal.Completion(args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 5
		}
		fmt.Print(script)
		return 0
	case "doctor":
		return cmdDoctor(args[1:])
	case "check":
		return cmdCheck(args[1:])
	case "apply":
		return cmdApply(args[1:])
	case "repo":
		return cmdRepo(args[1:])
	case "threads":
		return cmdThreads(args[1:])
	case "mcp-proxy":
		return cmdMCPProxy(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n%s", args[0], usage)
		return 5
	}
}

func parseFlags(fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 5, false
	}
	return 0, true
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	var opts internal.DoctorOpts
	var asJSON bool
	fs.StringVar(&opts.Home, "home", "", "home directory override")
	fs.StringVar(&opts.SkillsDir, "skills-dir", "", "skills directory override")
	fs.StringVar(&opts.MemoryDir, "memory-dir", "", "memory directory override")
	fs.StringVar(&opts.BinDir, "bin-dir", "", "local bin directory override")
	fs.BoolVar(&opts.Strict, "strict", false, "exit 1 when warnings exist")
	fs.BoolVar(&asJSON, "json", false, "structured JSON output")
	opts.RunLeaks = true
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	rep := internal.RunDoctor(opts)
	if err := internal.WriteReport(os.Stdout, rep, asJSON); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 5
	}
	return rep.Summary.ExitCode(opts.Strict)
}

func cmdCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	manifest := fs.String("manifest", "", "harness manifest path (default ~/.config/tdvorak/harness.yml)")
	strict := fs.Bool("strict", false, "exit 1 when warnings exist")
	asJSON := fs.Bool("json", false, "structured JSON output")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	rep := internal.RunManifestCheck(*manifest)
	if err := internal.WriteReport(os.Stdout, rep, *asJSON); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 5
	}
	return rep.Summary.ExitCode(*strict)
}

func cmdApply(args []string) int {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	manifest := fs.String("manifest", "", "harness manifest path (default ~/.config/tdvorak/harness.yml)")
	dryRun := fs.Bool("dry-run", false, "show canonical skill links without creating them")
	asJSON := fs.Bool("json", false, "structured JSON output")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	rep := internal.ApplyManifest(*manifest, *dryRun)
	if err := internal.WriteReport(os.Stdout, rep, *asJSON); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 5
	}
	return rep.Summary.ExitCode(false)
}

func cmdRepo(args []string) int {
	fs := flag.NewFlagSet("repo", flag.ContinueOnError)
	var opts internal.RepoOpts
	var strict, asJSON bool
	fs.StringVar(&opts.Root, "root", ".", "repository root")
	fs.BoolVar(&opts.Fix, "fix", false, "apply safe fixes (CLAUDE.md shim, renovate.json)")
	fs.BoolVar(&strict, "strict", false, "exit 1 when warnings exist")
	fs.BoolVar(&asJSON, "json", false, "structured JSON output")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	rep := internal.RunRepo(opts)
	if err := internal.WriteReport(os.Stdout, rep, asJSON); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 5
	}
	return rep.Summary.ExitCode(strict)
}

func cmdThreads(args []string) int {
	fs := flag.NewFlagSet("threads", flag.ContinueOnError)
	var opts internal.ThreadsOpts
	var asJSON bool
	fs.StringVar(&opts.DBPath, "db", "", "T3 Code sqlite database path")
	fs.IntVar(&opts.DaysStale, "days", 14, "mark active threads older than N days stale")
	fs.IntVar(&opts.StallMinutes, "stall-minutes", 30, "flag active runs/subagents idle for N minutes")
	watch := fs.Duration("watch", 0, "repeat inspection every duration (for example 5m)")
	fs.BoolVar(&asJSON, "json", false, "structured JSON output")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	for {
		rep := internal.InspectThreads(opts)
		if err := internal.WriteThreads(os.Stdout, rep, asJSON); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 5
		}
		if rep.Status == "error" {
			return 2
		}
		if *watch <= 0 {
			return 0
		}
		time.Sleep(*watch)
	}
}

func cmdMCPProxy(args []string) int {
	fs := flag.NewFlagSet("mcp-proxy", flag.ContinueOnError)
	var opts internal.MCPProxyOpts
	fs.StringVar(&opts.UpstreamURL, "upstream", "", "upstream streamable HTTP MCP URL")
	allow := fs.String("allow", "", "comma-separated tool allowlist exposed to the downstream client")
	headerEnvs := stringListFlag{}
	headerFiles := stringListFlag{}
	fs.Var(&headerEnvs, "header-env", "upstream header as KEY=ENVVAR; repeatable")
	fs.Var(&headerFiles, "header-file", "upstream header as KEY=PATH; repeatable")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	opts.AllowTools = internal.SplitCommaList(*allow)
	opts.HeaderEnv = headerEnvs
	opts.HeaderFile = headerFiles
	if err := internal.RunMCPProxy(os.Stdin, os.Stdout, opts); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 5
	}
	return 0
}

type stringListFlag []string

func (f *stringListFlag) String() string { return fmt.Sprint([]string(*f)) }
func (f *stringListFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}
