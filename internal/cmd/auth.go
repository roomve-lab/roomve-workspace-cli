package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/roomve-lab/roomve-workspace-cli/internal/auth"
	"github.com/roomve-lab/roomve-workspace-cli/internal/config"
	"github.com/roomve-lab/roomve-workspace-cli/internal/mcp"
)

func (a *app) authCmd() *cobra.Command {
	c := &cobra.Command{Use: "auth", Short: "Log in, log out and see who you are"}
	c.AddCommand(a.loginCmd(), a.logoutCmd(), a.authStatusCmd(), a.authTokenCmd())
	return c
}

func (a *app) loginCmd() *cobra.Command {
	var token, host string
	var withToken, noBrowser bool
	c := &cobra.Command{
		Use:   "login",
		Short: "Log in to Roomve Workspace",
		Long: `Log in to Roomve Workspace.

By default a page opens in your browser: log in to Roomve if asked, then press Allow. wr gets its access by
itself and renews it when needed (for up to a year).

On a computer without a browser (a server over SSH, CI), use a personal token instead: make one on
https://workspace.roomve.it/connect (Roomve MCP card, "Personal tokens"), then

  wr login --token rmcp_…
  echo "$TOKEN" | wr login --with-token

The environment variable ROOMVE_TOKEN also works, without saving anything.`,
		Example: "  wr login\n  wr login --token rmcp_XXXXXXXX",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if host != "" {
				a.cfg.Host = host
			}
			if withToken {
				line, err := bufio.NewReader(a.in).ReadString('\n')
				if err != nil && line == "" {
					return errors.New("no token on standard input")
				}
				token = line
			}
			token = strings.TrimSpace(token)
			var creds *config.Auth
			if token != "" {
				creds = &config.Auth{Kind: "token", AccessToken: token}
			} else {
				name := "Roomve CLI"
				if h, err := os.Hostname(); err == nil && h != "" {
					name += " (" + h + ")"
				}
				var err error
				creds, err = auth.BrowserLogin(cmd.Context(), a.cfg.BaseURL(), name, !noBrowser, func(s string) {
					fmt.Fprintln(a.errOut, s)
				})
				if err != nil {
					return err
				}
			}
			// Check the access before saving it.
			client := mcp.New(a.cfg.MCPURL(), staticToken(creds.AccessToken), "roomve-cli/"+Version)
			r, err := client.CallTool(cmd.Context(), "status", nil, nil)
			if err != nil {
				if errors.Is(err, mcp.ErrUnauthorized) {
					return errors.New("the server refused this token: check it on " + a.cfg.BaseURL() + "/connect")
				}
				return err
			}
			creds.User = accountName(r.Text())
			old := a.cfg.Auth
			a.cfg.Auth = creds
			if err := a.cfg.Save(); err != nil {
				return err
			}
			if old != nil && old.Kind == "oauth" {
				_ = auth.Revoke(context.Background(), old)
			}
			who := creds.User
			if who == "" {
				who = "your account"
			}
			fmt.Fprintf(a.errOut, "✓ Logged in to %s as %s\n", a.cfg.HostName(), who)
			if config.EnvToken() != "" {
				fmt.Fprintln(a.errOut, "! ROOMVE_TOKEN is set in the environment and wins over this login")
			}
			return nil
		},
	}
	c.Flags().StringVar(&token, "token", "", "a personal token (rmcp_…) made on the Connect page of Workspace")
	c.Flags().BoolVar(&withToken, "with-token", false, "read the token from standard input")
	c.Flags().BoolVar(&noBrowser, "no-browser", false, "print the login page instead of opening it")
	c.Flags().StringVar(&host, "host", "", "the Roomve Workspace to use (default "+config.DefaultHost+")")
	c.MarkFlagsMutuallyExclusive("token", "with-token")
	return c
}

func (a *app) logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Forget the login of this computer",
		Long: `Forget the login saved on this computer. A browser login is also ended on the server; a personal token
keeps working until you delete it on the Connect page of Workspace.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if a.cfg.Auth == nil {
				fmt.Fprintln(a.errOut, "Not logged in.")
				return nil
			}
			if err := auth.Revoke(cmd.Context(), a.cfg.Auth); err != nil {
				fmt.Fprintln(a.errOut, "! could not end the session on the server:", err)
			}
			kind := a.cfg.Auth.Kind
			a.cfg.Auth = nil
			if err := a.cfg.Save(); err != nil {
				return err
			}
			fmt.Fprintln(a.errOut, "✓ Logged out of", a.cfg.HostName())
			if kind == "token" {
				fmt.Fprintln(a.errOut, "  The personal token still works: delete it on", a.cfg.BaseURL()+"/connect", "if you no longer need it.")
			}
			return nil
		},
	}
}

func (a *app) authStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Who you are logged in as, and how",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			how := ""
			switch {
			case config.EnvToken() != "":
				how = "token from the environment (ROOMVE_TOKEN)"
			case a.cfg.Auth == nil:
				return fmt.Errorf("not logged in to %s: run `wr login`", a.cfg.HostName())
			case a.cfg.Auth.Kind == "oauth":
				how = "browser login, renewed by itself"
			default:
				how = "personal token " + mask(a.cfg.Auth.AccessToken)
			}
			r, err := a.call(cmd, "status", nil)
			if err != nil {
				return err
			}
			fmt.Fprintf(a.out, "%s\n  ✓ Logged in as %s (%s)\n", a.cfg.HostName(), accountName(r.Text()), how)
			if a.cfg.Project != "" {
				fmt.Fprintf(a.out, "  Default project: %s\n", a.cfg.Project)
			}
			return nil
		},
	}
}

func (a *app) authTokenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "token",
		Short: "Print the access token in use (for scripts and other MCP clients)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			tok, err := (&tokens{cfg: a.cfg}).Token(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Fprintln(a.out, tok)
			return nil
		},
	}
}

func (a *app) statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Your account: temporary space, image generations running, default model",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.show(cmd, "status", nil)
		},
	}
}

type staticToken string

func (s staticToken) Token(context.Context) (string, error) { return string(s), nil }
func (s staticToken) Refresh(context.Context) (bool, error) { return false, nil }

var accountRE = regexp.MustCompile(`(?m)^Account:\s*(.+)$`)

func accountName(status string) string {
	if m := accountRE.FindStringSubmatch(status); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func mask(t string) string {
	if len(t) <= 9 {
		return "…"
	}
	return t[:9] + "…"
}
