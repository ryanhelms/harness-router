package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	bundle "github.com/ryanhelms/marketplace/plugins/harness-router"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/adapters"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/config"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/egress"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/ingress"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/router"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/service"
	"github.com/ryanhelms/marketplace/plugins/harness-router/internal/telemetry"
	"gopkg.in/yaml.v3"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const version = "0.1.1"
const help = "harness-router init | start | stop | status | ui | logs | reload | doctor | detect | service <install|uninstall|status> | attach <name|all> | detach <name> | run <name> -- [args...] | print-env <protocol> | test-route <prompt> | eval-router | install-skill | version"

func main() {
	if _, ok := os.LookupEnv("GOMEMLIMIT"); !ok {
		debug.SetMemoryLimit(32 << 20)
	}
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, "harness-router:", e)
		os.Exit(1)
	}
}
func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
func load(home string) (*config.Store, error) {
	s := &config.Store{}
	if e := s.Reload(home); e != nil {
		return nil, e
	}
	return s, nil
}
func flagPresent(args []string, key string) bool {
	for _, a := range args {
		if a == key {
			return true
		}
	}
	return false
}
func newExclusive(path string, b []byte) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	ce := f.Close()
	if e != nil {
		return e
	}
	return ce
}
func initialize(ctx context.Context, home string, args []string) error {
	options := flag.NewFlagSet("init", flag.ContinueOnError)
	endpoint := options.String("local-url", "", "direct local Ollama URL")
	model := options.String("model", "qwen2.5:1.5b", "local Ollama model")
	if e := options.Parse(args); e != nil {
		return e
	}
	if e := os.MkdirAll(home, 0700); e != nil {
		return e
	}
	path := filepath.Join(home, "config.yaml")
	if _, e := os.Stat(path); os.IsNotExist(e) {
		c := config.Defaults()
		if *endpoint == "" {
			*endpoint = "http://127.0.0.1:11434"
			if directOllama("http://127.0.0.1:11435") {
				*endpoint = "http://127.0.0.1:11435"
			}
		}
		if !config.IsLoopback(*endpoint) {
			return errors.New("--local-url must point to a direct loopback inference engine")
		}
		old := c.Decision[0]
		m := c.Models[old]
		m.URL = *endpoint
		m.Model = *model
		id := "ollama/" + *model
		c.Models = map[string]config.Model{id: m}
		c.Decision = []string{id}
		for k := range c.Tiers {
			c.Tiers[k] = []string{id}
		}
		if e = c.Validate(); e != nil {
			return e
		}
		b, e := yaml.Marshal(c)
		if e != nil {
			return e
		}
		if e = newExclusive(path, b); e != nil && !os.IsExist(e) {
			return e
		}
	} else if e != nil {
		return e
	}
	if config.Token() == "" {
		path := filepath.Join(home, ".env")
		if e := newExclusive(path, []byte("HARNESS_ROUTER_TOKEN="+config.Random()+"\n")); e != nil && !os.IsExist(e) {
			return e
		}
		if e := config.LoadEnv(home); e != nil {
			return e
		}
		if config.Token() == "" {
			return errors.New("set HARNESS_ROUTER_TOKEN in the existing private .env or environment")
		}
	}
	return evaluate(ctx, home)
}
func directOllama(base string) bool {
	c := http.Client{Timeout: 350 * time.Millisecond, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer c.CloseIdleConnections()
	res, e := c.Get(base + "/api/version")
	if e != nil {
		return false
	}
	defer res.Body.Close()
	var v struct{ Version string }
	return res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&v) == nil && v.Version != ""
}
func evaluate(ctx context.Context, home string) error {
	s, e := load(home)
	if e != nil {
		return e
	}
	c := s.Load()
	cli := egress.New()
	router.Warm(ctx, c, cli)
	report, e := router.Evaluate(ctx, c, cli, bundle.Eval)
	if e != nil {
		return e
	}
	if e = printJSON(report); e != nil {
		return e
	}
	if !report.Passed {
		return errors.New("live calibration gate failed; inspect the scorecard, adjust the decision model or thresholds and rerun eval-router")
	}
	return nil
}
func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(help)
		return nil
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Println(version)
		return nil
	}
	ctx := context.Background()
	home := config.Home()
	if e := config.LoadEnv(home); e != nil {
		return e
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	ensure := func(c context.Context) (service.Runtime, error) { return service.Start(c, home, exe) }
	switch args[0] {
	case "init":
		return initialize(ctx, home, args[1:])
	case "eval-router":
		return evaluate(ctx, home)
	case "serve":
		return serve(ctx, home, args[1:])
	case "start":
		if d, err := devUIOption(args); err != nil {
			return err
		} else if d != "" {
			os.Setenv("HARNESS_ROUTER_DEV_UI", d)
		}
		if flagPresent(args, "--debug-payloads") {
			os.Setenv("HARNESS_ROUTER_DEBUG_PAYLOADS", "1")
		}
		rt, e := ensure(ctx)
		if e != nil {
			return e
		}
		return printJSON(rt)
	case "status":
		rt, e := service.Status(ctx, home)
		if e != nil {
			return e
		}
		return printJSON(rt)
	case "detect", "attach", "detach", "run", "print-env":
		return adapters.Command(ctx, args, home, ensure, os.Stdout)
	case "doctor":
		s, e := load(home)
		if e != nil {
			return e
		}
		if e = s.Load().Validate(); e != nil {
			return e
		}
		if _, e = service.Status(ctx, home); e != nil {
			return e
		}
		if e = adapters.Doctor(ctx, home); e != nil {
			return e
		}
		fmt.Println("Configuration, daemon identity and adapters verified.")
		return nil
	case "service":
		if len(args) < 2 {
			return errors.New("service install, uninstall or status required")
		}
		msg, e := service.Manage(ctx, args[1], home, exe, flagPresent(args, "--port-80"), flagPresent(args, "--dry-run"))
		if msg != "" {
			fmt.Println(msg)
		}
		return e
	case "install-skill":
		return installSkill(args[1:])
	case "logs":
		p := filepath.Join(home, "daemon.log")
		f, e := os.Open(p)
		if e != nil {
			return e
		}
		defer f.Close()
		_, e = io.Copy(os.Stdout, f)
		return e
	case "stop", "reload", "test-route", "ui":
		rt, e := service.Status(ctx, home)
		if e != nil {
			return e
		}
		base := "http://127.0.0.1:" + strconv.Itoa(rt.Port)
		path := "/_router/" + args[0]
		var body any
		switch args[0] {
		case "test-route":
			if len(args) < 2 {
				return errors.New("test-route needs a prompt")
			}
			cwd, _ := os.Getwd()
			body = map[string]string{"prompt": strings.Join(args[1:], " "), "cwd": cwd, "harness": "test-route"}
		case "ui":
			path = "/_router/ui/ticket"
		}
		var result map[string]any
		if e = ingress.Control(ctx, base, config.Token(), path, body, &result); e != nil {
			return e
		}
		if args[0] == "ui" {
			ticket, ok := result["ticket"].(string)
			if !ok {
				return errors.New("invalid UI ticket")
			}
			u := rt.URL + "/#ticket=" + ticket
			if flagPresent(args, "--print") {
				fmt.Println(u)
				return nil
			}
			if e = openBrowser(u); e != nil {
				return e
			}
			fmt.Println(rt.URL)
			return nil
		}
		return printJSON(result)
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], help)
	}
}
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Run()
}
func serve(ctx context.Context, home string, args []string) error {
	s, e := load(home)
	if e != nil {
		return e
	}
	c := s.Load()
	lease, rt, e := service.Acquire(ctx, home, version, c.Port80 || flagPresent(args, "--port-80"))
	if e != nil {
		return e
	}
	if lease == nil {
		return printJSON(rt)
	}
	defer lease.Close()
	store, e := telemetry.Open(home, c.Mirror)
	if e != nil {
		return e
	}
	defer store.Close()
	server := ingress.New(s, home, config.Token(), store)
	defer server.Close()
	root, err := devUIOption(args)
	if err != nil {
		return err
	}
	if root != "" {
		if err = server.UI.UseDevelopmentAssets(root); err != nil {
			return err
		}
	}
	server.Health = lease.Health
	lease.SetHandler(server)
	alive, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	server.OnStop = stop
	if flagPresent(args, "--debug-payloads") || os.Getenv("HARNESS_ROUTER_DEBUG_PAYLOADS") == "1" {
		if e = server.EnablePayloadDebug(alive); e != nil {
			return e
		}
	}
	httpd := &http.Server{Handler: server, ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 64 << 10}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-alive.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpd.Shutdown(timeout)
	}()
	go watch(alive, s, home)
	e = httpd.Serve(lease.Listener)
	stop()
	<-done
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}
func watch(ctx context.Context, s *config.Store, home string) {
	p := filepath.Join(home, "config.yaml")
	last, _ := os.Stat(p)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now, e := os.Stat(p)
			if e == nil && (last == nil || !os.SameFile(last, now) || last.ModTime() != now.ModTime() || last.Size() != now.Size()) {
				if e = s.Reload(home); e != nil {
					fmt.Fprintln(os.Stderr, "config reload:", e)
				}
				last = now
			}
		}
	}
}

func devUIOption(args []string) (string, error) {
	for i, a := range args {
		if a == "--dev-ui" {
			if i+1 == len(args) {
				return "", errors.New("--dev-ui needs the local dashboard asset directory")
			}
			return filepath.Abs(args[i+1])
		}
	}
	return os.Getenv("HARNESS_ROUTER_DEV_UI"), nil
}
