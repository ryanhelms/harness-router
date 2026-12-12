package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	bundle "github.com/ryanhelms/harness-router"
	"github.com/ryanhelms/harness-router/internal/adapters"
	"github.com/ryanhelms/harness-router/internal/buildinfo"
	"github.com/ryanhelms/harness-router/internal/config"
	"github.com/ryanhelms/harness-router/internal/egress"
	"github.com/ryanhelms/harness-router/internal/ingress"
	"github.com/ryanhelms/harness-router/internal/kernel/loader"
	"github.com/ryanhelms/harness-router/internal/mcp"
	"github.com/ryanhelms/harness-router/internal/router"
	"github.com/ryanhelms/harness-router/internal/service"
	"github.com/ryanhelms/harness-router/internal/telemetry"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var version = bundle.PackageVersion()

const help = "harness-router harness <list|doctor|profiles|set-profile|reset-profile|install|login|ensure|operation|cancel> | session <start|list|get|send|attach|events|claim|release|approve|interrupt|stop|diff|retry> | fanout <run|watch|events|results|retry|synthesize|share> | stats [get|traces] | jobs [list|get|cancel|retry] | spi-provider [--contract agent-invocation@0.1] | spi-register [--force] | setup | init | enable-images [--model ming|flux3] | config <get|preview|apply|try|verify> | rules <get|schema|preview|apply|reset> | mcp | native-turn [--harness <name>] | start | stop | status | ui | logs | reload | doctor [--json] | detect [--all|--json] | service <install|uninstall|status> | attach <name|all> | detach <name> | run <name> -- [args...] | print-env <protocol> | test-route <prompt> | eval-router | install-skill | version"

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
func evaluate(ctx context.Context, home string) error {
	s, e := load(home)
	if e != nil {
		return e
	}
	c := s.Load()
	if !c.SetupVerified() {
		return config.ErrSetupRequired
	}
	cli := egress.NewForHome(home)
	router.Warm(ctx, c, cli)
	fixture := bundle.Eval
	if !c.TierFirst() {
		fixture = nil
	}
	report, e := router.Evaluate(ctx, c, cli, fixture)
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
		if flagPresent(args, "--json") {
			return printJSON(buildinfo.Current())
		}
		fmt.Println(version)
		return nil
	}
	if args[0] == "native-hook" || args[0] == "native-turn" {
		return nativeCommand(args, os.Stdin, os.Stdout)
	}
	ctx := context.Background()
	home := config.Home()
	if args[0] == "spi-provider" {
		return runSPIProviderCLI(ctx, home, args[1:], os.Stdin, os.Stdout)
	}
	if args[0] == "spi-register" {
		return runSPIRegisterCLI(args[1:], os.Stdout)
	}
	if args[0] == "detect" && len(args) == 2 && (args[1] == "--all" || args[1] == "--json") {
		return operationCLI(ctx, home, []string{"harness", "list", "--json"}, os.Stdin, os.Stdout)
	}
	if args[0] == "native-complete" {
		return nativeComplete(ctx, home, args[1:], os.Stdin, os.Stdout)
	}
	switch args[0] {
	case "session", "fanout", "harness", "stats", "jobs":
		err := operationCLI(ctx, home, args, os.Stdin, os.Stdout)
		if err != nil {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"error": err.Error()})
		}
		return err
	}
	if args[0] == "config" {
		return configCLIResult(configCommand(ctx, home, args[1:], os.Stdin, os.Stdout))
	}
	if args[0] == "rules" {
		return configCLIResult(runRules(args[1:], os.Stdin, os.Stdout))
	}
	if args[0] == "mcp" {
		if len(args) != 1 {
			return errors.New("mcp uses the current working directory and takes no arguments")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		return mcp.Serve(ctx, os.Stdin, os.Stdout, exe, cwd)
	}
	if args[0] == "init" || args[0] == "setup" {
		return initialize(ctx, home, args[1:])
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	ensure := func(c context.Context) (service.Runtime, error) { return service.Start(c, home, exe) }
	// Credentials in the router environment belong to the decision/gateway
	// process. A native harness must inherit exactly its caller's environment.
	if args[0] == "run" {
		s, err := load(home)
		if err != nil || config.CheckSetupReceipt(home, s.Load()) != nil {
			return config.ErrSetupRequired
		}
		if !s.Load().TierFirst() {
			return adapters.Command(ctx, args, home, ensure, os.Stdout)
		}
	}
	if err := config.LoadEnv(home); err != nil {
		return err
	}

	switch args[0] {
	case "start", "attach", "print-env", "run", "test-route":
		if err := checkReady(home); err != nil {
			return err
		}
	}
	switch args[0] {
	case "enable-images":
		return enableImages(home, args[1:])
	case "eval-router":
		return runEvaluation(ctx, home, args[1:])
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
		cli := buildinfo.Current()
		pin := buildinfo.WrapperPin()
		issues := []string{}
		if err := checkReady(home); err != nil {
			issues = append(issues, err.Error())
		}
		if err := adapters.Doctor(ctx, home); err != nil {
			issues = append(issues, err.Error())
		}
		rt, err := service.Status(ctx, home)
		if err != nil {
			issues = append(issues, "router daemon unavailable")
			if pin != "" && pin != cli.Digest {
				issues = append(issues, "plugin checksum does not match the CLI")
			}
		} else {
			issues = append(issues, buildinfo.Compare(cli, rt.Build, pin)...)
		}
		// A disabled plugin is not an issue: doctor reports it and what it
		// took with it.
		plugins, err := doctorPlugins(ctx, home)
		if err != nil {
			issues = append(issues, "plugins: "+err.Error())
		}
		if flagPresent(args, "--json") {
			if e := printJSON(map[string]any{"cli": cli, "daemon": rt.Build, "wrapper_pin": pin, "plugins": plugins, "issues": issues}); e != nil {
				return e
			}
		} else {
			for _, line := range plugins.lines() {
				fmt.Println(line)
			}
		}
		if len(issues) > 0 {
			return errors.New(strings.Join(issues, ". "))
		}
		if !flagPresent(args, "--json") {
			fmt.Printf("Verified CLI and daemon %s (%s), protocol %d, %s.\n", cli.Version, cli.Source, cli.Protocol, strings.Join(cli.Features, ", "))
		}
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
		if e != nil && args[0] == "ui" {
			if err := config.PrepareDashboard(home, func() error {
				if err := config.LoadEnv(home); err != nil {
					return err
				}
				return ensureRouterToken(home)
			}); err != nil {
				return err
			}
			rt, e = ensure(ctx)
		}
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
			link, err := dashboardLink(ctx, rt.URL, base, config.Token())
			if err != nil {
				return err
			}
			if flagPresent(args, "--print") {
				fmt.Println(link)
				return nil
			}
			if err := openBrowser(link); err != nil {
				return err
			}
			fmt.Println(rt.URL)
			return nil
		}
		var result map[string]any
		if e = ingress.Control(ctx, base, config.Token(), path, body, &result); e != nil {
			return e
		}
		return printJSON(result)
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], help)
	}
}

// Require explicit confirmation of workspace binding. Older running daemons
// accept the ticket request but grant an unscoped session.
func dashboardLink(ctx context.Context, publicURL, base, token string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve dashboard working directory: %w", err)
	}
	var reply struct {
		Ticket        string
		Scoped        bool
		SetupRequired bool `json:"setup_required"`
	}
	if err := ingress.Control(ctx, base, token, "/_router/ui/ticket", map[string]string{"cwd": cwd}, &reply); err != nil {
		return "", err
	}
	if !reply.Scoped {
		return "", errors.New("the running daemon does not support workspace-scoped dashboards; restart it with the current binary")
	}
	if len(reply.Ticket) != 64 {
		return "", errors.New("invalid UI ticket")
	}
	page := "/"
	if reply.SetupRequired {
		page = "/routing.html"
	}
	return publicURL + page + "#ticket=" + reply.Ticket, nil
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

// pluginReport is doctor's plugins section: the plugins that plugins.disabled
// turns off and the contributions their slots took with them.
type pluginReport struct {
	Disabled []disabledPlugin   `json:"disabled"`
	Lost     []lostContribution `json:"lost"`
}

// disabledPlugin is a plugin plugins.disabled names. Linked is false when
// this build does not include it, as with images under -tags no_images.
type disabledPlugin struct {
	ID     string `json:"id"`
	Linked bool   `json:"linked"`
}

// lostContribution is a contribution dropped because its slot's owner is
// disabled.
type lostContribution struct {
	Plugin string `json:"plugin"`
	Slot   string `json:"slot"`
}

// doctorPlugins loads the linked plugins with the plugins: settings, as
// the daemon does at startup but without linking them, and reports what
// is off. It reads plugins: without a transaction and starts nothing.
func doctorPlugins(ctx context.Context, home string) (pluginReport, error) {
	report := pluginReport{Disabled: []disabledPlugin{}, Lost: []lostContribution{}}
	linked := linkedPlugins(home)
	entries := make([]loader.Entry, len(linked))
	for i, p := range linked {
		entries[i] = p.Entry
	}
	backend, err := selectBackend(entries)
	if err != nil {
		return report, err
	}
	settings, err := readPluginSettings(ctx, backend)
	if err != nil {
		return report, err
	}
	loaded, err := loader.Load(entries, settings)
	if err != nil {
		return report, err
	}
	defer loaded.Close()
	for _, id := range settings.Disabled {
		report.Disabled = append(report.Disabled, disabledPlugin{ID: id, Linked: slices.Contains(loaded.Disabled, id)})
	}
	for _, c := range loaded.Lost {
		report.Lost = append(report.Lost, lostContribution{Plugin: c.Plugin, Slot: c.Slot})
	}
	return report, nil
}

// lines is the report as doctor prints it.
func (r pluginReport) lines() []string {
	var out []string
	for _, p := range r.Disabled {
		line := "Plugin " + p.ID + " is disabled by plugins.disabled."
		if !p.Linked {
			line = "Plugin " + p.ID + " is disabled by plugins.disabled; this build does not include it."
		}
		out = append(out, line)
	}
	for _, c := range r.Lost {
		out = append(out, "The "+c.Plugin+" contribution to "+c.Slot+" is off: its slot's owner is disabled.")
	}
	return out
}

func serve(ctx context.Context, home string, args []string) error {
	// Plugins load before the daemon takes its lease: no backend, or one
	// that fails, stops startup before anything can route.
	plugins, e := compose(ctx, home, linkedPlugins(home))
	if e != nil {
		return e
	}
	defer plugins.Close()
	s := plugins.store
	c := s.Load()
	// The service can show setup status while locked. Inference and native
	// submissions check the verified configuration before making a decision.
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
	server := plugins.server(home, config.Token(), store)
	server.DashboardURL = rt.URL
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
	go watch(alive, s, home, plugins.plugins)
	e = httpd.Serve(lease.Listener)
	stop()
	<-done
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}

// watch reloads the store when its policy backend reports a change or the
// setup receipt changes on disk. plugins: is read only at startup: when a
// reload finds it changed, watch logs that a restart is required and
// reloads nothing else for it.
func watch(ctx context.Context, s *config.Store, home string, loaded config.Plugins) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	watchChanges(ctx, s.Backend(home), filepath.Join(home, config.SetupFile), ticker.C, func() {
		if err := s.Reload(home); err != nil {
			fmt.Fprintln(os.Stderr, "config reload:", err)
			return
		}
		if c := s.Load(); c != nil && !samePlugins(loaded, c.Plugins) {
			fmt.Fprintln(os.Stderr, "config reload: plugins: changed; restart required to apply it")
		}
	})
}

// watchChanges calls reload once for each policy change the backend reports
// and once for each change to the receipt file. The receipt is not a backend
// key, so it keeps a stat poll on each tick. A receipt change already present when a
// policy change arrives shares that reload.
func watchChanges(ctx context.Context, b config.Backend, receipt string, tick <-chan time.Time, reload func()) {
	changes, err := b.Watch(ctx, config.PolicyKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config watch:", err)
		changes = nil
	}
	last, _ := os.Stat(receipt)
	receiptChanged := func() bool {
		now, _ := os.Stat(receipt)
		changed := statChanged(last, now)
		last = now
		return changed
	}
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-changes:
			if !ok {
				changes = nil
				continue
			}
			receiptChanged()
			reload()
		case <-tick:
			if receiptChanged() {
				reload()
			}
		}
	}
}

// statChanged compares presence, file identity, modification time and size.
func statChanged(before, now os.FileInfo) bool {
	return (now == nil) != (before == nil) || (now != nil && before != nil && (!os.SameFile(before, now) || before.ModTime() != now.ModTime() || before.Size() != now.Size()))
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
