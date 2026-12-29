package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"sort"
	"strings"
	"syscall"

	"github.com/candyflipline/mnemonic/internal/config"
	pushrun "github.com/candyflipline/mnemonic/internal/push"
	"github.com/candyflipline/mnemonic/internal/redact"
)

var commands = map[string]func(args []string) error{
	"push": push,
	"held": held,
	"init": initCmd,
}

func main() {
	if len(os.Args) < 2 || commands[os.Args[1]] == nil {
		names := make([]string, 0, len(commands))
		for name := range commands {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintf(os.Stderr, "usage: mnemonic %s [flags]\n", strings.Join(names, "|"))
		os.Exit(2)
	}
	if err := commands[os.Args[1]](os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "mnemonic:", err)
		os.Exit(1)
	}
}

func push(args []string) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	configPath := fs.String("config", "~/.mnemonic/config.toml", "path to the client config TOML")
	watch := fs.Bool("watch", false, "stay resident and push each write within 5 s")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, red, err := loadPush(*configPath)
	if err != nil {
		return err
	}
	if *watch {
		runtime.GOMAXPROCS(1)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return pushrun.Watch(ctx, cfg, red, os.Stdout)
	}
	stats, err := pushrun.Run(context.Background(), cfg, red)
	if err != nil {
		return err
	}
	fmt.Println(stats)
	return nil
}

// held prints the files, one path per line on stdin, that the server stores in
// full. A cleanup deletes nothing this does not print.
func held(args []string) error {
	fs := flag.NewFlagSet("held", flag.ContinueOnError)
	configPath := fs.String("config", "~/.mnemonic/config.toml", "path to the client config TOML")
	if err := fs.Parse(args); err != nil {
		return err
	}
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	cfg, red, err := loadPush(*configPath)
	if err != nil {
		return err
	}
	paths, err := pushrun.Held(context.Background(), cfg, red, strings.FieldsFunc(string(in), func(r rune) bool { return r == '\n' }))
	if err != nil {
		return err
	}
	for _, p := range paths {
		fmt.Println(p)
	}
	return nil
}

func loadPush(configPath string) (config.Client, pushrun.Redactor, error) {
	cfg, err := config.LoadClient(configPath)
	if err != nil {
		return cfg, nil, err
	}
	red, err := redact.New(cfg.Redaction.ExtraPatterns)
	return cfg, red, err
}
