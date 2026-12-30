// Command anneal is the hybrid desktop shell: the stable, high-traffic UI is
// plain Go/Fyne, while experimental surfaces (the harness panel first) are
// Risor scripts embedded as gui.CanvasObject widgets.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"time"

	"fyne.io/fyne/v2"
	fyneapp "fyne.io/fyne/v2/app"
	"github.com/uidbz/anneal/assets"
	"github.com/uidbz/anneal/core/agent"
	coreapp "github.com/uidbz/anneal/core/app"
	"github.com/uidbz/anneal/core/config"
)

func main() {
	rebuild := flag.Bool("rebuild-index", false, "re-index all sessions into tie and exit")
	checkUI := flag.Bool("check-ui", false, "compile the scripted pane and exit")
	checkHarness := flag.Bool("check-harness", false, "validate harness components and exit")
	scriptUI := flag.Bool("script-ui", false, "run a full-window scripted UI from ANNEAL_UI_DIR (e2e/dev)")
	checkScriptUI := flag.Bool("check-script-ui", false, "compile the ANNEAL_UI_DIR scripted UI and exit")
	sendTask := flag.String("send", "", "developer: auto-send this task after boot")
	quitAfterRun := flag.Bool("quit-after-run", false, "developer: quit after the auto-sent run finishes")
	serverAddr := flag.String("server", "", "attach to a remote anneald (host:port or unix:/path) instead of embedding the core")
	token := flag.String("token", "", "auth token for -server (default: $ANNEAL_AUTH_TOKEN)")
	workDir := flag.String("C", "", "project directory to work in (same meaning as anneald -work)")
	workAlias := flag.String("work", "", "alias for -C")
	flag.Parse()

	// The instance's project is its working directory; chdir before the core
	// is built so permissions, skills, MCP and tie all see the right root.
	if dir := firstNonEmpty(*workDir, *workAlias); dir != "" {
		if err := os.Chdir(dir); err != nil {
			log.Fatalf("anneal: -C %s: %v", dir, err)
		}
	}

	// Developer profiling: ANNEAL_PPROF=127.0.0.1:6060 exposes net/http/pprof.
	// Off by default; the endpoint is plain HTTP with no auth, so bind loopback.
	if addr := os.Getenv("ANNEAL_PPROF"); addr != "" {
		go func() {
			log.Printf("anneal: pprof on http://%s/debug/pprof/", addr)
			_ = http.ListenAndServe(addr, nil)
		}()
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("anneal: %v", err)
	}
	if *serverAddr != "" {
		cfg.UI.Backend = *serverAddr
	}
	tok := *token
	if tok == "" {
		tok = os.Getenv("ANNEAL_AUTH_TOKEN")
	}

	paneSrc, err := paneSource(cfg.UI.PaneDir)
	if err != nil {
		log.Fatalf("anneal: pane missing: %v", err)
	}

	// The scripted-UI check runs against the local core even in remote mode:
	// it compiles a driver UI, it does not need a backend.
	if *scriptUI || *checkScriptUI {
		a, err := coreapp.New()
		if err != nil {
			log.Fatalf("anneal: %v", err)
		}
		if err := runScriptUI(a, *checkScriptUI); err != nil {
			log.Fatalf("anneal: %v", err)
		}
		return
	}

	// Remote mode: the GUI is a thin client over the wire protocol; no local
	// core is constructed (one instance == one project, docs/USING.md).
	// -check-ui still works here: it compiles the pane over the remote shell
	// and exits instead of opening a window.
	if cfg.UI.Backend != "" {
		if err := runRemote(cfg, paneSrc, tok, *sendTask, *quitAfterRun, *checkUI); err != nil {
			log.Fatalf("anneal: %v", err)
		}
		return
	}

	a, err := coreapp.New()
	if err != nil {
		log.Fatalf("anneal: %v", err)
	}
	if *checkUI {
		if _, err := newScriptPane(nil, paneSrc,
			paneCapabilities{Events: true}, a.Bus, a.HarnessAPI(), paneEvent); err != nil {
			log.Fatalf("anneal: pane compile: %v", err)
		}
		fmt.Println("anneal: pane compiles")
		return
	}
	if *checkHarness {
		fmt.Println("anneal:", agent.FormatHarnessInfo(a.Runner.HarnessInfo()))
		return
	}
	if *rebuild {
		if err := a.Tie.Connect(); err != nil {
			log.Fatalf("anneal: tie connect: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		n, err := a.Runner.RebuildIndex(ctx)
		if err != nil {
			log.Fatalf("anneal: rebuild: %v", err)
		}
		fmt.Printf("anneal: re-indexed %d sessions\n", n)
		return
	}

	fyneApp := fyneapp.New()
	win := fyneApp.NewWindow("Anneal")
	sh, err := newShell(a, &localBackend{a: a}, a.Cfg, fyneApp, win, paneSrc)
	if err != nil {
		log.Fatalf("anneal: UI: %v", err)
	}
	sh.autoSend = *sendTask
	sh.autoQuit = *quitAfterRun
	win.SetContent(sh.root)
	win.Resize(fyne.NewSize(1280, 800))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sh.start(ctx)
	win.ShowAndRun()
}

// runRemote boots the same shell against a remote anneald backend.
func runRemote(cfg *config.Config, paneSrc, token, sendTask string, quitAfterRun, checkUI bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rb, err := dialRemote(ctx, "", cfg.UI.Backend, token)
	if err != nil {
		return fmt.Errorf("connect %s: %w", cfg.UI.Backend, err)
	}
	fyneApp := fyneapp.New()
	win := fyneApp.NewWindow("Anneal")
	sh, err := newShell(nil, rb, cfg, fyneApp, win, paneSrc)
	if err != nil {
		return fmt.Errorf("UI: %w", err)
	}
	if checkUI {
		// -check-ui in remote mode: newShell built the pane over the remote
		// connection; that is the whole check — exit instead of opening a
		// window (otherwise the gate hangs whenever a backend is configured).
		fmt.Println("anneal: pane compiles")
		return nil
	}
	sh.autoSend = sendTask
	sh.autoQuit = quitAfterRun
	win.SetContent(sh.root)
	win.Resize(fyne.NewSize(1280, 800))

	runCtx, stop := context.WithCancel(context.Background())
	defer stop()
	sh.start(runCtx)
	win.ShowAndRun()
	return nil
}

// paneSource prefers an on-disk pane script (config `ui.pane_dir`, then the
// full script-UI dir for co-located development) and falls back to the
// embedded copy.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func paneSource(configDir string) (string, error) {
	dirs := []string{
		configDir,
		os.Getenv("ANNEAL_PANE_DIR"),
		os.Getenv("ANNEAL_UI_DIR"),
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if b, err := os.ReadFile(dir + "/harness.risor"); err == nil {
			return string(b), nil
		}
	}
	b, err := assets.UI.ReadFile("ui/harness.risor")
	return string(b), err
}
