// ClashDog — a lightweight pure-TUI Clash subscription manager.
//
//	clashdog                     launch the TUI
//	clashdog refresh [-s NAME]   headless refresh + summary table
//	clashdog test [-s NAME]      latency-test a subscription's nodes
//	clashdog version             print version
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
	tea "github.com/charmbracelet/bubbletea"

	"clashdog/internal/app"
	"clashdog/internal/clashparse"
	"clashdog/internal/config"
	"clashdog/internal/latency"
	"clashdog/internal/ui"
)

var version = "dev" // overridden via -ldflags "-X main.version=..."

func main() {
	path, cmd, rest := parseArgs(os.Args[1:])
	switch cmd {
	case "":
		if err := runTUI(path); err != nil {
			fatal(err)
		}
	case "refresh":
		fs := flag.NewFlagSet("refresh", flag.ExitOnError)
		sub := fs.String("s", "", "refresh only this subscription")
		_ = fs.Parse(rest)
		if err := runRefresh(path, *sub); err != nil {
			fatal(err)
		}
	case "test":
		fs := flag.NewFlagSet("test", flag.ExitOnError)
		sub := fs.String("s", "", "latency-test this subscription")
		_ = fs.Parse(rest)
		if err := runTest(path, *sub); err != nil {
			fatal(err)
		}
	case "version":
		fmt.Println("clashdog", version)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
}

// parseArgs extracts -config PATH from anywhere in args and returns
// (configPath, subcommand, remaining args).
func parseArgs(args []string) (path, cmd string, rest []string) {
	rest = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-config" || a == "--config":
			if i+1 < len(args) {
				path = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "-config=") || strings.HasPrefix(a, "--config="):
			path = a[strings.Index(a, "=")+1:]
		default:
			rest = append(rest, a)
		}
	}
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		cmd = rest[0]
		rest = rest[1:]
	}
	return path, cmd, rest
}

func usage() {
	fmt.Print(`ClashDog — lightweight Clash subscription manager (TUI)

Usage:
  clashdog                     launch the TUI
  clashdog refresh [-s NAME]   fetch subscriptions headlessly, print summary
  clashdog test [-s NAME]      latency-test a subscription's nodes
  clashdog version             print version

Flags:
  -config PATH                 config file (default %APPDATA%\ClashDog\config.yaml)
`)
}

func resolvePath(p string) string {
	if p != "" {
		return p
	}
	if d, err := config.DefaultPath(); err == nil {
		return d
	}
	return "config.yaml"
}

func runTUI(path string) error {
	a, err := app.New(resolvePath(path), version)
	if err != nil {
		return err
	}
	defer a.Close()
	p := tea.NewProgram(ui.New(a), tea.WithAltScreen())
	_, err = p.Run()
	return err
}

func runRefresh(path, subName string) error {
	a, err := app.New(resolvePath(path), version)
	if err != nil {
		return err
	}
	defer a.Close()

	var targets []config.Subscription
	if subName != "" {
		_, s := a.Cfg.FindSub(subName)
		if s == nil {
			return fmt.Errorf("subscription %q not found", subName)
		}
		targets = []config.Subscription{*s}
	} else {
		targets = a.Cfg.Subs
	}
	if len(targets) == 0 {
		fmt.Println("no subscriptions configured — add one in the TUI (press a)")
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	rowf := func(name, nodes, quota, exp, status string) string {
		return fmt.Sprintf("%s %6s  %-24s %-18s %s", padR(name, 22), nodes, quota, exp, status)
	}
	fmt.Println(rowf("NAME", "NODES", "QUOTA", "EXPIRES", "STATUS"))
	fails := 0
	for _, sub := range targets {
		prof, _, err := a.RefreshSub(ctx, sub.Name)
		if err != nil {
			fails++
			fmt.Println(rowf(truncRunes(sub.Name, 22), "–", "–", "–", "✗ "+err.Error()))
			continue
		}
		q := prof.Quota
		quotaStr := "–"
		if q.Has && q.Total > 0 {
			quotaStr = fmt.Sprintf("%s/%s (%.0f%%)",
				clashparse.FormatBytes(q.Used()), clashparse.FormatBytes(q.Total), q.Percent())
		}
		exp := "–"
		if t := q.ExpireTime(); !t.IsZero() {
			exp = t.Format("2006-01-02")
		}
		fmt.Println(rowf(sub.Name, fmt.Sprint(len(prof.Proxies)), quotaStr, exp,
			fmt.Sprintf("%d groups", len(prof.Groups))))
	}
	if fails > 0 {
		fmt.Printf("\n%d/%d failed\n", fails, len(targets))
		return fmt.Errorf("%d refresh(es) failed", fails)
	}
	return nil
}

func runTest(path, subName string) error {
	a, err := app.New(resolvePath(path), version)
	if err != nil {
		return err
	}
	defer a.Close()

	var sub config.Subscription
	if subName != "" {
		_, s := a.Cfg.FindSub(subName)
		if s == nil {
			return fmt.Errorf("subscription %q not found", subName)
		}
		sub = *s
	} else if len(a.Cfg.Subs) == 1 {
		sub = a.Cfg.Subs[0]
	} else {
		return fmt.Errorf("pick a subscription with -s NAME")
	}

	prof, ok := a.Store.LoadProfile(sub.Name)
	if !ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		prof, _, err = a.RefreshSub(ctx, sub.Name)
		if err != nil {
			return fmt.Errorf("fetch %q: %w", sub.Name, err)
		}
	}
	if len(prof.Proxies) == 0 {
		return fmt.Errorf("no nodes in %q", sub.Name)
	}

	fmt.Printf("testing %d nodes of %q ...\n", len(prof.Proxies), sub.Name)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	ch := make(chan latency.Result, len(prof.Proxies)+1)
	go latency.TestAll(ctx, prof.Proxies, 5*time.Second, 24, ch)

	var results []latency.Result
	for r := range ch {
		results = append(results, r)
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].OK != results[j].OK {
			return results[i].OK
		}
		return results[i].Ms < results[j].Ms
	})
	alive := 0
	for _, r := range results {
		if r.OK {
			alive++
			fmt.Printf("  %7d ms  %s\n", r.Ms, r.Name)
		} else {
			fmt.Printf("  %8s   %s\n", "timeout", r.Name)
		}
	}
	fmt.Printf("\n%d/%d alive\n", alive, len(results))
	return nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "clashdog:", err)
	os.Exit(1)
}

func truncRunes(s string, w int) string {
	rs := []rune(s)
	if len(rs) <= w {
		return s
	}
	return string(rs[:w-1]) + "…"
}

// padR pads (or truncates) to w display columns, CJK-aware.
func padR(s string, w int) string {
	if wid := runewidth.StringWidth(s); wid < w {
		return s + strings.Repeat(" ", w-wid)
	}
	return truncRunes(s, w)
}