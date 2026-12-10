// Package cmd holds the commands of wr.
package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/roomve-lab/roomve-workspace-cli/internal/auth"
	"github.com/roomve-lab/roomve-workspace-cli/internal/config"
	"github.com/roomve-lab/roomve-workspace-cli/internal/mcp"
)

// Version is set by the release build (-ldflags "-X …/internal/cmd.Version=1.2.3"); `go install …@v1.2.3` gives the
// module version instead.
var Version = "dev"

func init() {
	if Version != "dev" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		Version = strings.TrimPrefix(info.Main.Version, "v")
	}
}

// app is the state shared by the commands of one run.
type app struct {
	cfg     *config.Config
	client  *mcp.Client
	jsonOut bool
	out     io.Writer
	errOut  io.Writer
	in      io.Reader
}

// tokens gives the client the token of the environment or the saved login, renewing an OAuth login when needed.
type tokens struct {
	cfg *config.Config
	mu  sync.Mutex
}

func (t *tokens) Token(ctx context.Context) (string, error) {
	if tok := config.EnvToken(); tok != "" {
		return tok, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.cfg.Auth
	if a == nil || a.AccessToken == "" {
		return "", errors.New("not logged in: run `wr login` (or set ROOMVE_TOKEN)")
	}
	if a.Kind == "oauth" && !a.ExpiresAt.IsZero() && time.Until(a.ExpiresAt) < time.Minute {
		if err := auth.Refresh(ctx, a); err != nil {
			return "", err
		}
		if err := t.cfg.Save(); err != nil {
			return "", err
		}
	}
	return a.AccessToken, nil
}

func (t *tokens) Refresh(ctx context.Context) (bool, error) {
	if config.EnvToken() != "" {
		return false, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.cfg.Auth
	if a == nil || a.Kind != "oauth" {
		return false, nil
	}
	if err := auth.Refresh(ctx, a); err != nil {
		return false, err
	}
	return true, t.cfg.Save()
}

// Execute runs wr and returns the exit code.
func Execute() int {
	a := &app{out: os.Stdout, errOut: os.Stderr, in: os.Stdin}
	root := a.rootCmd()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "wr:", err)
		return 1
	}
	return 0
}

func (a *app) rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "wr",
		Short: "Roomve Workspace from the command line",
		Long: `wr works with Roomve Workspace from the terminal: projects and their shared folders, tasks, the
roadmap, the wiki, the temporary space and image generation. It uses the same service as Roomve MCP
(https://workspace.roomve.it/mcp), as the person who logged in.

Start with:  wr login`,
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			a.cfg = cfg
			a.client = mcp.New(cfg.MCPURL(), &tokens{cfg: cfg}, "roomve-cli/"+Version)
			return nil
		},
	}
	root.PersistentFlags().BoolVar(&a.jsonOut, "json", false, "print the raw result of the tool as JSON")
	root.SetVersionTemplate("wr {{.Version}}\n")
	root.AddGroup(&cobra.Group{ID: "core", Title: "Commands:"}, &cobra.Group{ID: "more", Title: "More:"})
	for _, c := range []*cobra.Command{a.projectCmd(), a.taskCmd(), a.epicCmd(), a.wikiCmd(), a.fileCmd(), a.imageCmd()} {
		c.GroupID = "core"
		root.AddCommand(c)
	}
	for _, c := range []*cobra.Command{a.authCmd(), a.loginCmd(), a.logoutCmd(), a.statusCmd(), a.toolCmd()} {
		c.GroupID = "more"
		root.AddCommand(c)
	}
	root.SetHelpCommandGroupID("more")
	root.SetCompletionCommandGroupID("more")
	return root
}

// call runs a tool and prints its text (or its JSON with --json). A tool error becomes the error of the command.
func (a *app) call(cmd *cobra.Command, tool string, args map[string]any) (*mcp.Result, error) {
	var progress mcp.Progress
	if term.IsTerminal(int(os.Stderr.Fd())) && !a.jsonOut {
		progress = func(p, total float64, msg string) {
			if msg == "" {
				msg = "working"
			}
			fmt.Fprintf(a.errOut, "\r\033[K%s…", msg)
		}
	}
	r, err := a.client.CallTool(cmd.Context(), tool, args, progress)
	if progress != nil {
		fmt.Fprint(a.errOut, "\r\033[K")
	}
	if err != nil {
		return nil, err
	}
	if r.IsError {
		return r, errors.New(strings.TrimSpace(r.Text()))
	}
	return r, nil
}

// show runs a tool and prints the result.
func (a *app) show(cmd *cobra.Command, tool string, args map[string]any) error {
	r, err := a.call(cmd, tool, args)
	if err != nil {
		return err
	}
	return a.print(r)
}

func (a *app) print(r *mcp.Result) error {
	if a.jsonOut {
		enc := json.NewEncoder(a.out)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	text := r.Text()
	if text != "" {
		fmt.Fprintln(a.out, strings.TrimRight(text, "\n"))
	}
	return nil
}

// project is the project of a command: the flag, then ROOMVE_PROJECT, then `wr project use`.
func (a *app) project(cmd *cobra.Command) (string, error) {
	if f := cmd.Flags().Lookup("project"); f != nil && f.Value.String() != "" {
		return f.Value.String(), nil
	}
	if p := os.Getenv("ROOMVE_PROJECT"); p != "" {
		return p, nil
	}
	if a.cfg.Project != "" {
		return a.cfg.Project, nil
	}
	return "", errors.New("which project? Pass --project <name or id>, or set a default with `wr project use <name>`")
}

func addProjectFlag(c *cobra.Command) {
	c.Flags().StringP("project", "p", "", "project name or id (default: the one of `wr project use`)")
}

// confirm asks before something that cannot be undone; --yes skips it, and without a terminal it is required.
func (a *app) confirm(cmd *cobra.Command, question string) error {
	if yes, _ := cmd.Flags().GetBool("yes"); yes {
		return nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New(question + " Pass --yes to confirm")
	}
	fmt.Fprintf(a.errOut, "%s [y/N] ", question)
	line, _ := bufio.NewReader(a.in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "s", "si", "sì":
		return nil
	}
	return errors.New("cancelled")
}

func addYesFlag(c *cobra.Command) {
	c.Flags().BoolP("yes", "y", false, "do not ask for confirmation")
}

// readText reads a value given as text, or as a file with --x-file (- for stdin).
func (a *app) readText(cmd *cobra.Command, textFlag, fileFlag string) (string, bool, error) {
	if cmd.Flags().Changed(fileFlag) {
		name, _ := cmd.Flags().GetString(fileFlag)
		var data []byte
		var err error
		if name == "-" {
			data, err = io.ReadAll(a.in)
		} else {
			data, err = os.ReadFile(name)
		}
		if err != nil {
			return "", false, err
		}
		return string(data), true, nil
	}
	if cmd.Flags().Changed(textFlag) {
		v, _ := cmd.Flags().GetString(textFlag)
		return v, true, nil
	}
	return "", false, nil
}
