package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/eval"

	"github.com/BrianOGG/cloud-harness/internal/hooks"
	"github.com/BrianOGG/cloud-harness/internal/imageinput"
	"github.com/BrianOGG/cloud-harness/internal/modelconfig"
	"github.com/BrianOGG/cloud-harness/internal/notify"
	"github.com/BrianOGG/cloud-harness/internal/program"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/security"
	workspacesnapshot "github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	"github.com/BrianOGG/cloud-harness/internal/tools"
	"github.com/BrianOGG/cloud-harness/internal/trace"
	"github.com/BrianOGG/cloud-harness/internal/transport"
	"github.com/BrianOGG/cloud-harness/internal/workspaceroot"
)

var version = "0.0.1-dev"

// StateNew connections can keep net/http.Shutdown waiting even when every
// handler has finished. Bound draining so connection and SQLite cleanup still
// fit inside the caller's shutdown grace (see serveStopGrace in serve_test.go).
const serveShutdownTimeout = time.Second

// serveRunStopTimeout bounds how long serve waits for cancelled runs to unwind.
const serveRunStopTimeout = 5 * time.Second

func main() {
	if len(os.Args) > 1 && os.Args[1] == "worker" {
		program.ServeWorker(os.Stdin, os.Stdout)
		return
	}
	os.Exit(Main(os.Args[1:], os.Stdout, os.Stderr))
}

// Main runs one CLI invocation. It is split from main so tests can call it.
func Main(args []string, stdout, stderr io.Writer) int {
	return MainWithIO(args, os.Stdin, stdout, stderr)
}

// MainWithIO runs one CLI invocation with an injectable stdin reader.
func MainWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "-v", "--version":
		_, _ = fmt.Fprintf(stdout, "cloud-harness %s %s\n", version, config.DefaultListen)
		return 0
	case "help", "-h", "--help":
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	case "serve":
		return cmdServe(args[1:], stdin, stdout, stderr)
	case "remote", "bot", "devices":
		return cmdAdmin(args, stdout, stderr)
	case "service":
		return cmdService(args[1:], stdout, stderr)
	case "run":
		return cmdRun(args[1:], stdout, stderr)
	case "chat":
		return cmdChat(args[1:], stdin, stdout, stderr)
	case "compact":
		return cmdCompact(args[1:], stdout, stderr)
	case "runs":
		return cmdRuns(args[1:], stdout, stderr)
	case "trace":
		return cmdTrace(args[1:], stdout, stderr)
	case "isolation":
		return cmdIsolation(stdout, stderr)
	case "program":
		return cmdProgram(args[1:], stdout, stderr)
	case "eval":
		return cmdEval(args[1:], stdout, stderr)
	case "retain":
		return cmdRetain(args[1:], stdout, stderr)
	case "rewind":
		return cmdRewind(args[1:], stdin, stdout, stderr)
	case "doctor":
		return cmdDoctor(args[1:], stdout, stderr)
	case "stats":
		return cmdStats(args[1:], stdout, stderr)
	case "export":
		return cmdExport(args[1:], stdout, stderr)
	case "migrate-db":
		return cmdMigrateDB(args[1:], stdout, stderr)
	case "review":
		return cmdReview(args[1:], stdout, stderr)
	case "worktrees":
		return cmdWorktrees(args[1:], stdout, stderr)
	case "agents":
		return cmdAgents(args[1:], stdout, stderr)
	case "skill", "/skill":
		return cmdSkill(args[1:], stdout, stderr)
	case "repomap":
		return cmdRepoMap(args[1:], stdout, stderr)
	case "policy":
		return cmdPolicy(args[1:], stdout, stderr)
	case "trust":
		return cmdTrust(args[1:], stdin, stdout, stderr)
	case "update":
		return cmdUpdate(args[1:], stdin, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n%s\n", args[0], usage)
		return 2
	}
}

const usage = `Cloud Harness

  cloud-harness version
  cloud-harness update [--check] [--yes] [--json]
  cloud-harness service install [--workspace DIR] | start | restart | stop | status
  cloud-harness remote enable [--port 8443] | disable | status
  cloud-harness bot enable | disable | status | configure [--main-id ID] [--auto-fetch-mb MB]
  cloud-harness devices issue --name NAME [--scope client|dispatch|approve] | list | revoke ID
  cloud-harness serve [--worktree] [--addr 127.0.0.1:19421] [--preview-addr 127.0.0.1:19448] [--preview-public-url URL] [--http-token TOKEN] [--http-allowed-hosts HOST[,HOST]] [--db path] [--workspace dir] [--workspace-root DIR]... [--provider openai|openai-responses|anthropic]
  cloud-harness run --message TEXT [--plan] [--stream] [--worktree] [--no-repomap] [--db path] [--workspace dir] [--provider openai|openai-responses|anthropic]
  cloud-harness chat [--message TEXT] [--session ID] [--stream=false] [--worktree] [--db path] [--workspace dir] [--provider openai|openai-responses|anthropic]
  cloud-harness compact --session ID [--db path] [--workspace dir] [--provider openai|openai-responses|anthropic]
  cloud-harness eval run --task TASK [--provider openai|openai-responses|anthropic] [--db path] [--workspace dir]
  cloud-harness eval suite [--live] [--provider openai|openai-responses|anthropic] [--db path] [--workspace dir] [--out path] [--compare path]
  cloud-harness eval compare BASELINE.json CURRENT.json
  cloud-harness runs list [--session ID] [--db path]
  cloud-harness runs inspect RUN_ID
  cloud-harness runs cancel RUN_ID
  cloud-harness runs recover [RUN_ID | --all-expired] [--db path] [--workspace dir]
  cloud-harness runs resume --decision approve|deny|child_done|reconcile_success|reconcile_fail [--answer TEXT] [--extra-model-calls N] [--extra-tokens N] [--extra-cost-usd USD] [--extra-seconds N] RUN_ID
  cloud-harness trace RUN_ID
  cloud-harness retain [--days N] [--sensitive-retention-days N] [--secret-retention-days N] [--prune-runs-days N] [--dry-run] [--db path]
  cloud-harness rewind RUN_ID --to SNAPSHOT_ID [--all|--code-only|--chat-only] [--yes] [--db path] [--workspace dir]
  cloud-harness doctor [--db path] [--workspace dir] [--provider openai|openai-responses|anthropic] [--json]
  cloud-harness stats [--days N] [--by day|model|run] [--db path] [--json]
  cloud-harness export RUN_ID [--out path] [--sanitize|--raw] [--force] [--json] [--db path]
  cloud-harness migrate-db --from PATH --to PATH [--force]
  cloud-harness review [--workspace dir] [--json] [--diff]
  cloud-harness agents [show NAME] [--workspace dir] [--json]
  cloud-harness /skill NAME [--workspace dir]
  cloud-harness worktrees list|diff|merge|discard [RUN_ID] [--workspace dir] [--db path]
  cloud-harness repomap [--dir path] [--max-bytes N]
  cloud-harness policy decisions [--run ID] [--tool NAME] [--effect allow|ask|deny] [--since RFC3339] [--limit N] [--db path] [--workspace dir] [--json]
  cloud-harness trust status|approve|revoke [--workspace dir] [--yes] [--json]
  cloud-harness isolation
  cloud-harness program check

Flags for runs resume come before the run id.
The API key is read only from OPENAI_API_KEY or ANTHROPIC_API_KEY. No provider is configured by default; configure a real API in Settings > Model Services.
Default listen address is 127.0.0.1:19421.`

type commonFlags struct {
	db                string
	provider          string
	addr              string
	workspace         string
	httpToken         string
	httpAllowInsecure bool
}

type multiStringFlag []string

func (m *multiStringFlag) String() string {
	if m == nil {
		return ""
	}
	return strings.Join(*m, ",")
}

func (m *multiStringFlag) Set(value string) error {
	*m = append(*m, value)
	return nil
}

// workspaceRootConfiguration gives command-line roots precedence over the
// environment. Either source replaces the default home root; serve adds the
// server workspace separately when constructing workspaceroot.Roots.
func workspaceRootConfiguration(flagValues multiStringFlag, env string) ([]string, bool) {
	if len(flagValues) > 0 {
		return append([]string(nil), flagValues...), true
	}
	if strings.TrimSpace(env) == "" {
		return nil, false
	}
	return workspaceroot.ParseList(env), true
}

func cmdCompact(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("compact", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	session := fs.String("session", "", "session id to compact")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*session) == "" {
		_, _ = fmt.Fprintln(stderr, "--session is required")
		return 2
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	mgr, db, err := openManager(context.Background(), cfg, c.workspaceOrDot())
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()
	defer mgr.Browser.Close()
	defer func() { stopRuns(mgr, stderr) }()
	providerStore, storeErr := config.NewCustomProviderStore()
	if storeErr != nil {
		_, _ = fmt.Fprintln(stderr, storeErr)
		return 1
	}
	if err := ensureDefaultCustomProvider(mgr, providerStore); err != nil {
		printCLIError(stderr, err)
		return 1
	}
	summary, err := mgr.CompactSessionWithJob(context.Background(), *session)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	_ = writeJSON(stdout, map[string]any{"session_id": *session, "summary": summary})
	return 0
}

func addCommon(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.db, "db", "", "sqlite database path")
	fs.StringVar(&c.provider, "provider", "", "openai, openai-responses, or anthropic")
	fs.StringVar(&c.addr, "addr", "", "listen address")
	fs.StringVar(&c.workspace, "workspace", "", "workspace root for file and command tools")
	fs.StringVar(&c.httpToken, "http-token", "", "bearer token for HTTP API")
	fs.BoolVar(&c.httpAllowInsecure, "http-allow-insecure", false, "deprecated; non-loopback HTTP binds still require --http-token")
	return c
}

func load(c *commonFlags, stderrs ...io.Writer) (config.Config, error) {
	cfg, err := config.Load("", nil)
	if err == nil && os.Getenv("CLOUD_HARNESS_CONFIG") == "" {
		cfg.Servers, err = config.LoadDefaultMCPServers()
		cfg.MCPServers = cfg.Servers
	}
	if err != nil {
		return config.Config{}, err
	}
	if c != nil {
		if c.db != "" {
			cfg.DBPath = c.db
		}
		if c.provider != "" {
			cfg.Provider = c.provider
		}
		if c.addr != "" {
			cfg.ListenAddr = c.addr
		}
		if c.httpToken != "" {
			cfg.HTTPToken = c.httpToken
		}
		if c.httpAllowInsecure {
			cfg.HTTPAllowInsecure = true
		}
	}
	if cfg.DBPath == config.DefaultDB && c != nil {
		workspace := c.workspace
		if workspace == "" {
			workspace = "."
		}
		if abs, err := filepath.Abs(workspace); err == nil {
			cfg.DBPath = filepath.Join(abs, config.DefaultDB)
			implicitDefault := c.db == "" && os.Getenv("CLOUD_HARNESS_DB") == ""
			if implicitDefault && len(stderrs) > 0 {
				warnLegacyDefaultDB(stderrs[0], abs)
			}
		}
	}
	if err := config.ValidateHTTPToken(cfg.HTTPToken); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

func openStore(ctx context.Context, cfg config.Config, workspace string) (string, *sqlite.DB, error) {
	if workspace == "" {
		workspace = "."
	}
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return "", nil, err
	}
	if cfg.DBPath == config.DefaultDB {
		cfg.DBPath = filepath.Join(abs, config.DefaultDB)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o755); err != nil && filepath.Dir(cfg.DBPath) != "." {
		return "", nil, err
	}
	db, err := sqlite.Open(ctx, cfg.DBPath)
	if err != nil {
		return "", nil, err
	}
	return abs, db, nil
}

func openManager(ctx context.Context, cfg config.Config, workspace string) (*agent.Manager, *sqlite.DB, error) {
	abs, db, err := openStore(ctx, cfg, workspace)
	if err != nil {
		return nil, nil, err
	}
	prov, err := providerBuilder(cfg)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	notifier, err := notify.New(cfg.Notify)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	if _, err := hooks.Load(abs); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	broker := tools.NewBroker(db, db)
	broker.SetCommandEnvAllow(cfg.CommandEnvAllow)
	broker.SetCommandLimits(tools.CommandLimits(cfg.CommandLimits))
	if err := tools.RegisterLocal(broker, abs); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	prices := cfg.ModelPrices
	if prices == nil {
		prices = map[string]config.ModelPrice{}
	}
	providerStore, err := config.NewCustomProviderStore()
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	catalog := provider.NewModelsDev(providerStore.Directory)
	catalog.Refresh(ctx)
	provider.SetModelCatalog(prov, catalog)
	providerResolver := func(id string) (provider.Provider, error) {
		custom, err := providerStore.Get(id)
		if err != nil {
			return nil, domain.E(domain.CodeProviderConfig, "selected custom provider is unavailable")
		}
		p := customModelProvider(custom)
		provider.SetModelCatalog(p, catalog)
		return p, nil
	}
	roleSettings, err := config.LoadModelRoleSettings()
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	routing, err := roleSettings.Apply(cfg.ModelRouting)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	summarizer, err := configuredSummarizer(prov, providerResolver, routing)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	var browserManager *browser.Manager
	baseDir, baseErr := browser.DefaultBaseDir()
	if baseErr == nil {
		browserManager = browser.NewManager(browser.Options{
			HighDPI:    cfg.Browser.HighDPI,
			BinaryPath: cfg.Browser.Binary, BaseDir: baseDir, Disabled: !cfg.Browser.EnabledValue(),
			IdleTimeout: time.Duration(cfg.Browser.IdleTimeoutMS) * time.Millisecond,
		})
	}
	mgr := &agent.Manager{Store: db, Provider: prov, ProviderResolver: providerResolver, Notifier: notifier, ApprovalBaseURL: cfg.Notify.ApprovalBaseURL, OwnerID: cfg.OwnerID, Broker: broker, Browser: browserManager, Workspace: abs, DisableSnapshots: cfg.DisableSnapshots,
		AutoCompactTurns: cfg.AutoCompactTurns, AutoCompactTokens: cfg.AutoCompactTokens, DisableAutoCompact: cfg.DisableAutoCompact,
		MemoryConsolidationThreshold: cfg.MemoryConsolidationThreshold, DisableMemoryConsolidation: cfg.DisableMemoryConsolidation,
		MaxRunTokens: cfg.MaxRunTokens, MaxRunCostUSD: cfg.MaxRunCostUSD, RuntimeLimits: cfg.RuntimeLimits, ModelPrices: prices, ModelRouting: &routing, Summarizer: summarizer}
	if err := mgr.RecoverMemoryJobs(ctx); err != nil {
		browserManager.Close()
		_ = db.Close()
		return nil, nil, err
	}
	return mgr, db, nil
}

// configuredSummarizer assembles the production post-hoc model. A fast role
// selects its profile (including a saved custom provider); without one the
// configured primary provider is used.
func ensureDefaultCustomProvider(mgr *agent.Manager, store config.CustomProviderStore) error {
	if mgr == nil || mgr.Provider != nil || mgr.ProviderResolver == nil {
		return nil
	}
	providers, err := store.List()
	if err != nil {
		return err
	}
	for _, candidate := range providers {
		if !candidate.HasAPIKey || len(candidate.Models) == 0 {
			continue
		}
		resolved, resolveErr := mgr.ProviderResolver(candidate.ID)
		if resolveErr != nil || resolved == nil {
			continue
		}
		mgr.Provider = resolved
		if mgr.Summarizer == nil {
			mgr.Summarizer = resolved
		}
		return nil
	}
	return nil
}

func configuredSummarizer(primary provider.Provider, resolver func(string) (provider.Provider, error), routing config.ModelRouting) (provider.Provider, error) {
	if primary == nil {
		return nil, nil
	}
	if _, profile, ok := routing.Profile(config.RoleFast); ok && profile.ProviderID != "" {
		if resolver == nil {
			return nil, domain.E(domain.CodeProviderConfig, "fast role requires a custom provider resolver")
		}
		selected, err := resolver(profile.ProviderID)
		if err != nil {
			return nil, err
		}
		if selected == nil {
			return nil, domain.E(domain.CodeProviderConfig, "fast role resolved to an unavailable provider")
		}
		return selected, nil
	}
	return primary, nil
}

func cmdEvalSuite(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("eval suite", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	live := fs.Bool("live", false, "run the real-model task subset")
	customProvider := fs.String("custom-provider", "", "saved custom provider name or ID from compatible-providers.json")
	modelOverride := fs.String("model", "", "override model ID when running live eval")
	tasksFlag := fs.String("tasks", "", "comma-separated subset of eval task IDs to run")
	outPath := fs.String("out", "", "write suite report JSON to file")
	comparePath := fs.String("compare", "", "compare suite report against baseline JSON file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	var prov provider.Provider
	if strings.TrimSpace(*customProvider) != "" {
		prov, err = resolveEvalCustomProvider(&cfg, strings.TrimSpace(*customProvider), strings.TrimSpace(*modelOverride))
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
	} else if strings.TrimSpace(*modelOverride) != "" {
		if cfg.Provider == "anthropic" {
			cfg.AnthropicModel = strings.TrimSpace(*modelOverride)
		} else {
			cfg.OpenAIModel = strings.TrimSpace(*modelOverride)
		}
	}
	if c.db == "" {
		cfg.DBPath = filepath.Join(os.TempDir(), "cloud-harness-eval-suite.db")
	}
	var selectedTasks []string
	for _, part := range strings.Split(*tasksFlag, ",") {
		if name := strings.TrimSpace(part); name != "" {
			selectedTasks = append(selectedTasks, name)
		}
	}
	var baseline eval.SuiteReport
	hasCompare := strings.TrimSpace(*comparePath) != ""
	if hasCompare {
		baseline, err = eval.LoadSuiteReport(*comparePath)
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
	}
	var report eval.SuiteReport
	if *live {
		report, err = eval.LiveSuiteWithOptions(context.Background(), eval.SuiteOptions{
			Config: cfg, Workspace: c.workspace, Provider: prov, Tasks: selectedTasks,
		})
	} else {
		report, err = eval.SuiteWithOptions(context.Background(), eval.SuiteOptions{
			Config: cfg, Workspace: c.workspace, Provider: prov, Tasks: selectedTasks,
		})
	}
	if err != nil {
		if report.Tasks > 0 {
			_ = writeJSON(stdout, report)
		}
		printCLIError(stderr, err)
		return 1
	}
	var cmp eval.SuiteComparison
	if hasCompare {
		cmp = eval.CompareSuiteReports(baseline, report)
	}
	if strings.TrimSpace(*outPath) != "" {
		if werr := eval.WriteSuiteReport(*outPath, report); werr != nil {
			_, _ = fmt.Fprintln(stderr, werr)
			return 1
		}
	}
	if hasCompare {
		report.Comparison = &cmp
		_, _ = fmt.Fprintln(stderr, cmp.Summary)
	}
	_ = writeJSON(stdout, report)
	if hasCompare {
		if cmp.HasRegression {
			return 1
		}
		return 0
	}
	if report.Passed != report.Tasks {
		return 1
	}
	return 0
}

var providerBuilder = buildProvider
var smokeProviderBuilder func() (provider.Provider, error)
var modelOptionsBuilder = configuredModelOptions

func buildProvider(cfg config.Config) (provider.Provider, error) {
	switch cfg.Provider {
	case "":
		return nil, nil
	case "mock":
		if smokeProviderBuilder != nil {
			return smokeProviderBuilder()
		}
		return nil, domain.E(domain.CodeInvalidArgument, "unknown provider "+cfg.Provider)
	case "openai":
		return &provider.OpenAICompatible{
			BaseURL:               cfg.OpenAIBaseURL,
			APIKey:                cfg.OpenAIAPIKey,
			Model:                 cfg.OpenAIModel,
			ReasoningReplay:       cfg.OpenAIReasoningReplay,
			PrivatePassthrough:    cfg.OpenAIPrivatePassthrough,
			DisableImages:         cfg.OpenAIDisableImages,
			ResponseHeaderTimeout: time.Duration(cfg.OpenAIHeaderTimeoutMS) * time.Millisecond,
			IdleTimeout:           time.Duration(cfg.OpenAIIdleTimeoutMS) * time.Millisecond,
			RetryBaseDelay:        time.Duration(cfg.OpenAIRetryBaseMS) * time.Millisecond,
		}, nil
	case "openai-responses":
		return &provider.OpenAIResponses{
			BaseURL:               cfg.OpenAIBaseURL,
			APIKey:                cfg.OpenAIAPIKey,
			Model:                 cfg.OpenAIModel,
			ReasoningReplay:       cfg.OpenAIReasoningReplay,
			DisableImages:         cfg.OpenAIDisableImages,
			ResponseHeaderTimeout: time.Duration(cfg.OpenAIHeaderTimeoutMS) * time.Millisecond,
			IdleTimeout:           time.Duration(cfg.OpenAIIdleTimeoutMS) * time.Millisecond,
			RetryBaseDelay:        time.Duration(cfg.OpenAIRetryBaseMS) * time.Millisecond,
		}, nil
	case "anthropic":
		return &provider.Anthropic{
			BaseURL: cfg.AnthropicBaseURL,
			APIKey:  cfg.AnthropicAPIKey,
			Model:   cfg.AnthropicModel,
		}, nil
	default:
		return nil, domain.E(domain.CodeInvalidArgument, "unknown provider "+cfg.Provider)
	}
}

func newServePreview(addr, publicURL string, excludedPorts []int) (*transport.PreviewProxy, net.Listener, *http.Server, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, nil, err
	}
	proxy := transport.NewPreviewProxy(transport.PreviewProxyOptions{
		ListenAddr:    listener.Addr().String(),
		PublicURL:     publicURL,
		ExcludedPorts: excludedPorts,
	})
	proxy.SetListenAddr(listener.Addr().String())
	return proxy, listener, proxy.NewHTTPServer(listener.Addr().String()), nil
}

func startServeQueues(ctx context.Context, apiServer *transport.Server) (context.CancelFunc, <-chan struct{}, <-chan struct{}) {
	queueCtx, stopQueue := context.WithCancel(ctx)
	queueStopped := make(chan struct{})
	go func() {
		defer close(queueStopped)
		apiServer.RunFollowUpQueue(queueCtx)
	}()
	goalStopped := make(chan struct{})
	go func() {
		defer close(goalStopped)
		apiServer.RunGoalQueue(queueCtx)
	}()
	return stopQueue, queueStopped, goalStopped
}

func cmdServe(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// Keep this optional credential out of child process environments,
	// including worktree setup, hooks and connector startup.
	githubClient := transport.NewGitHubClient(os.Getenv("CLOUD_HARNESS_GITHUB_TOKEN"))
	_ = os.Unsetenv("CLOUD_HARNESS_GITHUB_TOKEN")
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	desktop := fs.Bool("desktop", false, "use the desktop parent's private startup pipe")
	userService := fs.Bool("user-service", false, "使用 Linux 用户服务的私有管理套接字")
	useWorktree := fs.Bool("worktree", false, "run HTTP-created runs in retained isolated Git worktrees")
	defaultGate := os.Getenv("CLOUD_HARNESS_WORKTREE_TEST_COMMAND")
	if defaultGate == "" {
		defaultGate = "auto"
	}
	mergeGate := fs.String("worktree-test-command", defaultGate, "required test command for session worktree merges (quoted arguments supported; no shell)")
	allowedHosts := fs.String("http-allowed-hosts", "", "comma-separated extra Host header values accepted by the HTTP API")
	previewAddr := fs.String("preview-addr", os.Getenv("CLOUD_HARNESS_PREVIEW_ADDR"), "loopback listen address for isolated local port preview proxy (e.g. 127.0.0.1:19448)")
	previewPublicURL := fs.String("preview-public-url", os.Getenv("CLOUD_HARNESS_PREVIEW_PUBLIC_URL"), "public origin URL of the preview proxy (e.g. https://host.ts.net:8448)")
	var workspaceRootFlags multiStringFlag
	fs.Var(&workspaceRootFlags, "workspace-root", "absolute directory users may browse and select as a workspace (repeatable; replaces the default home root)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if len(strings.Fields(*mergeGate)) == 0 {
		_, _ = fmt.Fprintln(stderr, "--worktree-test-command requires a test command")
		return 2
	}
	if *desktop && c.addr == "" {
		c.addr = "127.0.0.1:0"
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	if *allowedHosts != "" {
		if cfg.HTTPAllowedHosts, err = config.ParseHTTPAllowedHosts(strings.Split(*allowedHosts, ",")); err != nil {
			printCLIError(stderr, err)
			return 1
		}
	}
	// On Windows, SIGTERM also covers console close, logoff, and shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var desktopReady chan func() bool
	if *desktop {
		// The desktop app has no terminal environment to carry keys.
		config.NewKeysInKeychain = true
		if err := configureDesktopHost(&cfg, stdin); err != nil {
			printCLIError(stderr, err)
			return 1
		}
		desktopReady = make(chan func() bool, 1)
		go watchDesktopParent(stdin, stdout, desktopReady, stop)
	}
	if err := cfg.ValidateBind(); err != nil {
		printCLIError(stderr, err)
		return 1
	}
	if *userService {
		if err := configureUserService(&cfg, *desktop); err != nil {
			printCLIError(stderr, err)
			return 1
		}
	}
	configuredRoots, useConfiguredRoots := workspaceRootConfiguration(workspaceRootFlags, os.Getenv("CLOUD_HARNESS_WORKSPACE_ROOTS"))
	home, err := os.UserHomeDir()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "workspace roots: home directory:", err)
		return 1
	}
	configDir, err := security.ConfigDirectory()
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	workspaceInput := c.workspaceOrDot()
	dbPathForRoots := cfg.DBPath
	if *useWorktree {
		absWorkspace, absErr := filepath.Abs(workspaceInput)
		if absErr != nil {
			_, _ = fmt.Fprintln(stderr, absErr)
			return 1
		}
		dbPathForRoots = worktreeDBPath(cfg, absWorkspace)
	}
	workspaceRoots, workspaceRootWarnings, err := workspaceroot.New(workspaceroot.Options{
		Workspace: workspaceInput, Home: home, ConfigDir: configDir, DBPath: dbPathForRoots,
		Configured: configuredRoots, UseConfigured: useConfiguredRoots,
	})
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	for _, warning := range workspaceRootWarnings {
		_, _ = fmt.Fprintln(stderr, "warning:", warning)
	}
	loopback, err := config.IsLoopback(cfg.ListenAddr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	defer func() { _ = listener.Close() }()
	var (
		previewProxy    *transport.PreviewProxy
		previewListener net.Listener
		previewSrv      *http.Server
	)
	if addr := strings.TrimSpace(*previewAddr); addr != "" {
		previewLoopback, lbErr := config.IsLoopback(addr)
		if lbErr != nil {
			_, _ = fmt.Fprintln(stderr, "invalid --preview-addr:", lbErr)
			return 1
		}
		if !previewLoopback {
			_, _ = fmt.Fprintln(stderr, "--preview-addr must bind to a loopback address (expose via Tailscale Serve or reverse proxy)")
			return 1
		}
		excluded := []int{}
		if tcpAddr, ok := listener.Addr().(*net.TCPAddr); ok && tcpAddr.Port > 0 {
			excluded = append(excluded, tcpAddr.Port)
		}
		previewProxy, previewListener, previewSrv, err = newServePreview(addr, strings.TrimSpace(*previewPublicURL), excluded)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "preview proxy listen:", err)
			return 1
		}
		defer func() { _ = previewListener.Close() }()
	}
	var desktopAddr string
	if *desktop {
		desktopAddr = listener.Addr().String()
		cfg.ListenAddr = desktopAddr
	}
	mgr, db, err := openRunManager(ctx, cfg, c.workspace, *useWorktree)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	mgr.EnableAutoMemory = true
	defer func() { _ = db.Close() }()
	// Browser runtimes are process children on non-Linux platforms, so normal
	// serve shutdown must close them explicitly rather than relying on Pdeathsig.
	defer mgr.Browser.Close()
	warnUntrusted(stderr, mgr.Workspace)
	mcpSet := startMCP(ctx, cfg, mgr, stderr)
	defer func() { _ = mcpSet.Close() }()
	if err := db.BackfillWorkspacePaths(ctx, workspaceRoots.Default); err != nil {
		printCLIError(stderr, err)
		return 1
	}
	pausedGoals, err := mgr.PauseGoalsOnStart(ctx)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	if pausedGoals > 0 {
		_, _ = fmt.Fprintf(stderr, "paused %d session goal(s) after server restart\n", pausedGoals)
	}
	if *useWorktree {
		cfg.DBPath = worktreeDBPath(cfg, mgr.Workspace)
	}
	diagnostics := serveDiagnostics{cfg: cfg, workspace: mgr.Workspace, mcp: mcpSet, doctorCache: &doctorCache{}}
	providerStore, err := config.NewCustomProviderStore()
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	catalog := provider.ModelCatalog(mgr.Provider)
	if catalog == nil {
		catalog = provider.NewModelsDev(providerStore.Directory)
	}
	terminals := transport.NewTerminalManager()
	defer terminals.Close()
	healthProviderName := ""
	if cfg.Provider == "" {
		if p, ok := firstEnabledCustomProvider(); ok {
			healthProviderName = strings.TrimSpace(p.Name)
			if healthProviderName == "" {
				healthProviderName = p.ID
			}
		}
	}
	models := modelOptionsBuilder(cfg)
	if *desktop {
		models = desktopModels(models, cfg.ModelRoles.Executor)
	}
	stateDir, err := transport.DeviceDirectory(cfg.DBPath)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	apiServer := &transport.Server{
		StateDir:      stateDir,
		GitHub:        githubClient,
		WorktreeMerge: sessionMergeOptions(mgr.Provider, db, *mergeGate),
		ModelsDev:     catalog,
		Manager:       mgr, Models: models, ProviderSettings: providerStore, ProviderName: healthProviderName, Token: cfg.HTTPToken, Stats: diagnostics.stats, Usage: diagnostics.usage, Doctor: diagnostics.doctor, WorkspaceRoots: &workspaceRoots,
		MCP:          mcpSet,
		Preview:      previewProxy,
		Terminals:    terminals,
		MCPFile:      config.ActiveMCPFile(providerStore.Directory),
		DesktopAddr:  desktopAddr,
		LoopbackBind: loopback, AllowedHosts: cfg.HTTPAllowedHosts,
	}
	srv := apiServer.NewHTTPServer(cfg.ListenAddr)
	if err := apiServer.RecoverExpired(ctx); err != nil {
		printCLIError(stderr, err)
		return 1
	}
	stopBot := apiServer.StartBot(ctx)
	defer stopBot()
	defer apiServer.CloseRemote()
	stopRemoteService := apiServer.StartRemoteService(ctx, srv, configDir, mgr.Workspace, cfg.DBPath, stderr)
	defer stopRemoteService()
	if *userService {
		stopAdmin, err := startServiceAdmin(srv, cfg.HTTPToken)
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
		defer stopAdmin()
	}
	stopQueue, queueStopped, goalStopped := startServeQueues(ctx, apiServer)
	defer func() { stopQueue(); <-queueStopped; <-goalStopped }()
	errCh := make(chan error, 2)
	if *desktop {
		desktopReady <- mgr.PrepareIdleShutdown
		if err := json.NewEncoder(stdout).Encode(map[string]any{"protocol": 1, "url": "http://" + cfg.ListenAddr}); err != nil {
			return 1
		}
	} else {
		safe, _ := json.Marshal(cfg.Redacted())
		displayAddr := serveDisplayAddr(cfg.ListenAddr, listener)
		_, _ = fmt.Fprintf(stdout, "listening on http://%s %s\n", displayAddr, safe)
		_, _ = fmt.Fprintf(stdout, "web ui: %s\n", localHTTPURL(displayAddr, "/ui"))
		if previewListener != nil {
			_, _ = fmt.Fprintf(stdout, "preview proxy listening on http://%s\n", previewListener.Addr().String())
		}
	}
	stopScheduler := apiServer.StartSkillScheduler(ctx, stderr)
	defer stopScheduler()
	go func() { errCh <- srv.Serve(listener) }()
	if previewSrv != nil && previewListener != nil {
		go func() { errCh <- previewSrv.Serve(previewListener) }()
	}
	if *userService {
		if err := notifyServiceReady(); err != nil {
			printCLIError(stderr, err)
			shutdownServeAll(srv, previewSrv)
			return 1
		}
	}
	select {
	case <-ctx.Done():
		stopScheduler()
		stopRuns(mgr, stderr)
		shutdownServeAll(srv, previewSrv)
		return 0
	case err := <-errCh:
		stopScheduler()
		stopRuns(mgr, stderr)
		shutdownServeAll(srv, previewSrv)
		if err != nil && err != http.ErrServerClosed {
			printCLIError(stderr, err)
			return 1
		}
		return 0
	}
}

// stopRuns cancels the runs executing in this process before the store
// closes. Each is recorded as CANCELLED first, which includes running its Stop
// hooks, so none is left RUNNING when one does not unwind within the timeout.
func stopRuns(mgr *agent.Manager, stderr io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), serveRunStopTimeout)
	defer cancel()
	if err := mgr.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		_, _ = fmt.Fprintln(stderr, "stopping runs:", err)
	}
}

func shutdownServeAll(servers ...*http.Server) {
	for _, srv := range servers {
		if srv != nil {
			shutdownServe(srv)
		}
	}
}

func shutdownServe(srv *http.Server) {
	shut, cancel := context.WithTimeout(context.Background(), serveShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil {
		// Shutdown leaves connections open on timeout. Close them before the
		// deferred store cleanup, also canceling any remaining request contexts.
		_ = srv.Close()
	}
}

// Replace the synthetic default label with the configured executor. The
// provider's own model is the executor when no profile is bound to that role.
func desktopModels(models []transport.ModelOption, executor string) []transport.ModelOption {
	if len(models) == 0 || models[0].ID != "default" {
		return models
	}
	profiles := models[1:]
	for i, option := range profiles {
		if option.ID == "profile:"+executor {
			copy(profiles[1:i+1], profiles[:i])
			profiles[0] = option
			return profiles
		}
	}
	if models[0].Model != "" {
		models[0].Name = models[0].Model
	}
	return models
}

func configuredModelOptions(cfg config.Config) []transport.ModelOption {
	out := []transport.ModelOption{}
	engine := cfg.Provider
	if engine == "" {
		return out
	}
	model := cfg.OpenAIModel
	if engine == "anthropic" {
		model = cfg.AnthropicModel
	}
	if model == "" {
		model = config.DefaultModel
	}
	fallback := ""
	if profile, ok := cfg.ModelProfiles[cfg.ModelRoles.Executor]; ok {
		model, fallback = profile.Model, profile.FallbackModel
	}
	out = append(out, transport.ModelOption{ID: "default", Name: "默认 · " + model, Model: model, FallbackModel: fallback, Provider: engine})
	names := make([]string, 0, len(cfg.ModelProfiles))
	for name := range cfg.ModelProfiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		profile := cfg.ModelProfiles[name]
		out = append(out, transport.ModelOption{ID: "profile:" + name, Name: name + " · " + profile.Model, Model: profile.Model, FallbackModel: profile.FallbackModel, Provider: engine})
	}
	return out
}

func cmdRun(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	message := fs.String("message", "", "user message")
	useWorktree := fs.Bool("worktree", false, "run in a retained Git worktree isolated from the workspace")
	planMode := fs.Bool("plan", false, "run in read-only plan mode")
	disableRepoMap := fs.Bool("no-repomap", false, "disable per-request workspace Repo-Map context")
	stream := fs.Bool("stream", false, "write model text to stderr as it is generated")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *message == "" {
		_, _ = fmt.Fprintln(stderr, "--message is required")
		return 2
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	ctx, stop := runWorktreeContext(*useWorktree)
	defer stop()
	mgr, db, err := openRunManager(ctx, cfg, c.workspaceOrDot(), *useWorktree)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()
	defer mgr.Browser.Close()
	defer func() { stopRuns(mgr, stderr) }()
	warnUntrusted(stderr, mgr.Workspace)
	mcpSet := startMCP(ctx, cfg, mgr, stderr)
	defer func() { _ = mcpSet.Close() }()
	mgr.DisableRepoMap = *disableRepoMap
	if *stream {
		// stdout stays one JSON document, so the text goes to stderr.
		mgr.Stream = newCLIStream(stderr, mgr.Store)
	}
	userText, images, err := imageinput.ParseAndLoad(*message, mgr.Workspace)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	ses, err := mgr.CreateSession(ctx)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	run, err := mgr.RunMessageWithOptions(ctx, ses.ID, userText, agent.RunOptions{Images: images, Plan: *planMode})
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	view := map[string]any{
		"session_id":   ses.ID,
		"run_id":       run.ID,
		"status":       run.Status,
		"wait_reason":  run.WaitReason,
		"final_answer": run.FinalAnswer,
		"error":        run.Error,
	}
	if *planMode {
		view["plan"] = true
	}
	_ = enc.Encode(view)
	printApprovalGuidance(stderr, run, cfg, c.workspaceOrDot())
	if run.Status == domain.RunFailed {
		return 1
	}
	return 0
}

func printCLIError(stderr io.Writer, err error) {
	_, _ = fmt.Fprint(stderr, err)
	if path := sqlite.DatabasePath(err); path != "" {
		_, _ = fmt.Fprintf(stderr, " (db: %s)", path)
	}
	_, _ = fmt.Fprintln(stderr)
}

func serveDisplayAddr(configured string, listener net.Listener) string {
	if listener == nil {
		return configured
	}
	_, port, err := net.SplitHostPort(configured)
	if err == nil && port == "0" {
		return listener.Addr().String()
	}
	return configured
}

func localHTTPURL(addr, path string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr + path
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + path
}

func approvalShellQuote(value string) string {
	return approvalShellQuoteForOS(value, runtime.GOOS)
}

func approvalShellQuoteForOS(value, goos string) string {
	if goos == "windows" {
		return powerShellQuote(value)
	}
	return shellQuote(value)
}

func printApprovalGuidance(stderr io.Writer, run storage.Run, cfg config.Config, workspace string) {
	if run.Status != domain.RunWaiting || run.WaitReason != domain.WaitApproval {
		return
	}
	if run.WorkspacePath != "" {
		workspace = run.WorkspacePath
	} else if abs, err := filepath.Abs(workspace); err == nil {
		workspace = abs
	}
	shellName := "shell"
	if runtime.GOOS == "windows" {
		shellName = "PowerShell"
	}
	_, _ = fmt.Fprintf(stderr, "run %s is waiting for approval; approve with this %s command: cloud-harness runs resume --decision approve --db %s --workspace %s", run.ID, shellName, approvalShellQuote(cfg.DBPath), approvalShellQuote(workspace))
	if cfg.Provider != "" {
		_, _ = fmt.Fprintf(stderr, " --provider %s", approvalShellQuote(cfg.Provider))
	}
	_, _ = fmt.Fprintf(stderr, " %s\n", run.ID)
	_, _ = fmt.Fprintln(stderr, "to allow similar edits automatically, configure .cloud-harness/policy.json (see docs/config.md)")
}

func cmdRuns(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "runs requires list, inspect, cancel, recover, or resume")
		return 2
	}
	fs := flag.NewFlagSet("runs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	session := fs.String("session", "", "session id for list")
	decision := fs.String("decision", "", "resume decision: approve, deny, child_done, reconcile_success, reconcile_fail")
	answer := fs.String("answer", "", "answer for an ask_user wait")
	extra := fs.Int("extra-model-calls", 0, "model calls to add when resuming a budget wait")
	extraTokens := fs.Int64("extra-tokens", 0, "tokens to add to a run token limit when resuming a budget wait")
	extraCost := fs.Float64("extra-cost-usd", 0, "USD to add to a run cost limit when resuming a budget wait")
	extraSeconds := fs.Int("extra-seconds", 0, "seconds to add to a run wall-clock duration limit when resuming a budget wait")
	allExpired := fs.Bool("all-expired", false, "recover all lease-expired running runs")
	var leadingID string
	parseArgs := args[1:]
	if (args[0] == "recover" || args[0] == "inspect" || args[0] == "cancel") && len(parseArgs) > 0 && !strings.HasPrefix(parseArgs[0], "-") {
		leadingID = parseArgs[0]
		parseArgs = parseArgs[1:]
	}
	if err := fs.Parse(parseArgs); err != nil {
		return 2
	}
	posArgs := fs.Args()
	if leadingID != "" {
		posArgs = append([]string{leadingID}, posArgs...)
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	ctx := context.Background()
	if args[0] == "list" || args[0] == "inspect" {
		_, db, err := openStore(ctx, cfg, c.workspace)
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
		defer func() { _ = db.Close() }()
		if args[0] == "list" {
			runs, err := db.ListRuns(ctx, *session)
			if err != nil {
				printCLIError(stderr, err)
				return 1
			}
			return writeJSON(stdout, runs)
		}
		if len(posArgs) != 1 {
			_, _ = fmt.Fprintln(stderr, "run id required")
			return 2
		}
		run, err := db.GetRun(ctx, posArgs[0])
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
		return writeJSON(stdout, run)
	}
	mgr, db, err := openManager(ctx, cfg, c.workspace)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()
	defer mgr.Browser.Close()
	defer func() { stopRuns(mgr, stderr) }()
	if args[0] == "recover" || args[0] == "resume" {
		// These continue a run, so a pending MCP call must find its tool registered.
		mcpSet := startMCP(ctx, cfg, mgr, stderr)
		defer func() { _ = mcpSet.Close() }()
	}
	switch args[0] {
	case "recover":
		if *allExpired {
			if len(posArgs) != 0 {
				_, _ = fmt.Fprintln(stderr, "cannot combine --all-expired with a run id")
				return 2
			}
			runs, err := mgr.RecoverExpiredIncludingLegacy(ctx)
			if err != nil {
				printCLIError(stderr, err)
				return 1
			}
			return writeJSON(stdout, runs)
		}
		if len(posArgs) != 1 {
			_, _ = fmt.Fprintln(stderr, "run id or --all-expired required")
			return 2
		}
		run, err := mgr.Recover(ctx, posArgs[0])
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
		return writeJSON(stdout, run)
	case "cancel", "resume":
		if len(posArgs) != 1 {
			_, _ = fmt.Fprintln(stderr, "run id required")
			return 2
		}
		id := posArgs[0]
		switch args[0] {
		case "cancel":
			run, err := mgr.Cancel(ctx, id)
			if err != nil {
				printCLIError(stderr, err)
				return 1
			}
			return writeJSON(stdout, run)
		default:
			run, err := mgr.Resume(ctx, id, agent.ResumeInput{Decision: *decision, Answer: *answer, ExtraModelCalls: *extra, ExtraTokens: *extraTokens, ExtraCostUSD: *extraCost, ExtraDurationSec: *extraSeconds})
			if err != nil {
				printCLIError(stderr, err)
				_ = writeJSON(stdout, run)
				return 1
			}
			code := writeJSON(stdout, run)
			printApprovalGuidance(stderr, run, cfg, c.workspaceOrDot())
			return code
		}
	default:
		_, _ = fmt.Fprintf(stderr, "unknown runs subcommand %q\n", args[0])
		return 2
	}
}

func cmdTrace(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("trace", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		_, _ = fmt.Fprintln(stderr, "run id required")
		return 2
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	ctx := context.Background()
	_, db, err := openStore(ctx, cfg, c.workspace)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()
	id := fs.Arg(0)
	run, err := db.GetRun(ctx, id)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	responses, err := db.ListVisibleResponses(ctx, id)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	batches, err := db.LoadBatches(ctx, id)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	siblings, err := db.ListRuns(ctx, run.SessionID)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	var children []trace.Node
	for _, other := range siblings {
		if other.ParentRunID == run.ID {
			children = append(children, trace.Node{
				ID: other.ID, ParentID: other.ParentRunID, SessionID: other.SessionID,
				Status: string(other.Status), WaitReason: string(other.WaitReason),
			})
		}
	}
	return writeJSON(stdout, trace.Assemble(run, responses, batches, children))
}

func cmdRetain(args []string, stdout, stderr io.Writer) int {
	code := 1
	_ = serializeWorktreeLifecycle(context.Background(), func() error {
		code = cmdRetainUnlocked(args, stdout, stderr)
		return nil
	})
	return code
}

func cmdRetainUnlocked(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("retain", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	days := fs.Int("days", -1, "delete history index rows older than this many days")
	sensitiveDays := fs.Int("sensitive-retention-days", -1, "delete sensitive events older than this many days (0 falls back to --days/retention_days)")
	secretDays := fs.Int("secret-retention-days", -1, "delete secret events older than this many days (0 falls back to --days/retention_days)")
	pruneRunsDays := fs.Int("prune-runs-days", 0, "delete terminal runs and child rows older than this many days")
	dryRun := fs.Bool("dry-run", false, "report history, event, run, and snapshot pruning without changing data")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *sensitiveDays < -1 || *secretDays < -1 {
		_, _ = fmt.Fprintln(stderr, "classified retention days must be non-negative")
		return 2
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	if root, pathErr := filepath.Abs(c.workspaceOrDot()); pathErr == nil {
		cfg.DBPath = worktreeDBPath(cfg, root)
	}
	n := *days
	if n < 0 {
		n = cfg.RetentionDays
	}
	sensitiveRetention := cfg.EffectiveSensitiveRetentionDays()
	if *sensitiveDays >= 0 {
		sensitiveRetention = *sensitiveDays
	}
	if sensitiveRetention == 0 {
		sensitiveRetention = n
	}
	secretRetention := cfg.EffectiveSecretRetentionDays()
	if *secretDays >= 0 {
		secretRetention = *secretDays
	}
	if secretRetention == 0 {
		secretRetention = n
	}
	ctx := context.Background()
	_, db, err := openStore(ctx, cfg, c.workspace)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()

	eventRetention := map[string]int{
		string(security.ClassSensitive): sensitiveRetention,
		string(security.ClassSecret):    secretRetention,
	}
	if n <= 0 && sensitiveRetention <= 0 && secretRetention <= 0 && *pruneRunsDays <= 0 {
		return writeJSON(stdout, map[string]any{
			"pruned": 0, "retention_days": n, "event_retention_days": eventRetention,
			"pruned_events": map[string]int{},
		})
	}

	now := time.Now().UTC()
	var prunedHistory int
	var cutHistory time.Time
	if n > 0 && !*dryRun {
		cutHistory = now.AddDate(0, 0, -n)
		pruned, err := db.PruneHistory(ctx, cutHistory)
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
		prunedHistory = pruned
	} else if n > 0 {
		cutHistory = now.AddDate(0, 0, -n)
		prunedHistory, err = db.PreviewPruneHistory(ctx, cutHistory)
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
	}

	prunedEvents := map[string]int{}
	eventsBefore := map[string]string{}
	for _, class := range []security.Classification{security.ClassSensitive, security.ClassSecret} {
		days := eventRetention[string(class)]
		if days <= 0 {
			continue
		}
		cutoff := now.AddDate(0, 0, -days)
		eventsBefore[string(class)] = cutoff.Format(time.RFC3339)
		var count int
		if *dryRun {
			count, err = db.PreviewPruneEventsByClassification(ctx, class, cutoff)
		} else {
			count, err = db.PruneEventsByClassification(ctx, class, cutoff)
		}
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
		prunedEvents[string(class)] = count
	}

	if *pruneRunsDays <= 0 {
		out := map[string]any{
			"pruned": prunedHistory, "retention_days": n,
			"event_retention_days": eventRetention, "pruned_events": prunedEvents,
			"events_before": eventsBefore,
		}
		if n > 0 {
			out["before"] = cutHistory.Format(time.RFC3339)
		}
		if *dryRun {
			out["dry_run"] = true
		}
		return writeJSON(stdout, out)
	}

	cutRuns := now.AddDate(0, 0, -*pruneRunsDays)
	worktreePlan := planWorktreeReclamation(ctx, c.workspaceOrDot(), cfg.DBPath, cutRuns)
	var pruneRes storage.PruneRunsResult
	if *dryRun {
		pruneRes, err = db.PreviewPruneRuns(ctx, cutRuns)
	} else {
		pruneRes, err = db.PruneRuns(ctx, cutRuns)
	}
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}

	pending, err := db.PendingSnapshotReclamation(ctx)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	groups := make(map[string][]storage.WorkspaceSnapshot)
	if *dryRun {
		pending = append(pending, pruneRes.Snapshots...)
	}
	for _, rec := range pending {
		groups[rec.WorkspaceID] = append(groups[rec.WorkspaceID], rec)
	}
	workspaceIDs := make([]string, 0, len(groups))
	for workspaceID := range groups {
		workspaceIDs = append(workspaceIDs, workspaceID)
	}
	sort.Strings(workspaceIDs)
	workspaceReports := make([]workspaceReclamationReport, 0, len(workspaceIDs))
	var reclaimedWorkspaces int
	for _, workspaceID := range workspaceIDs {
		records := groups[workspaceID]
		workspacePath := ""
		for _, rec := range records {
			if rec.WorkspacePath != "" {
				workspacePath = rec.WorkspacePath
				break
			}
		}
		if workspacePath == "" {
			if currentID, idErr := workspacesnapshot.WorkspaceIDForPath(c.workspaceOrDot()); idErr == nil && currentID == workspaceID {
				workspacePath = c.workspaceOrDot()
			}
		}
		report := workspaceReclamationReport{WorkspaceID: workspaceID, Workspace: workspacePath, Snapshots: len(records)}
		if workspacePath == "" {
			report.Error = "workspace path is unavailable"
		} else {
			stats, reclaimErr := workspacesnapshot.ReclaimWorkspaceSnapshotObjects(ctx, workspacePath, workspaceID, records, *dryRun)
			report.Objects, report.Bytes = stats.Objects, stats.Bytes
			if reclaimErr == nil && !*dryRun {
				reclaimErr = db.FinishSnapshotReclamation(ctx, records)
			}
			if reclaimErr != nil {
				report.Error = reclaimErr.Error()
			}
		}
		if report.Error != "" {
			if !*dryRun {
				_, _ = fmt.Fprintf(stderr, "warning: snapshot object reclamation failed for workspace %s (%s): %s\n", workspaceID, workspacePath, report.Error)
			}
		} else if !*dryRun {
			reclaimedWorkspaces++
		}
		workspaceReports = append(workspaceReports, report)
	}

	worktreeReports := reclaimOrphanWorktrees(ctx, c.workspaceOrDot(), db, worktreePlan, *dryRun)
	out := map[string]any{
		"worktree_reclamation":  worktreeReports,
		"pruned":                prunedHistory,
		"retention_days":        n,
		"event_retention_days":  eventRetention,
		"pruned_events":         prunedEvents,
		"events_before":         eventsBefore,
		"prune_runs_days":       *pruneRunsDays,
		"prune_runs_before":     cutRuns.Format(time.RFC3339),
		"pruned_runs":           pruneRes.RunsDeleted,
		"deleted_runs":          pruneRes.RunsDeleted,
		"deleted_details":       pruneRes.Tables,
		"tables":                pruneRes.Tables,
		"dry_run":               *dryRun,
		"deleted_snapshots":     pruneRes.SnapshotsDeleted,
		"snapshots_to_delete":   pruneRes.SnapshotsToDelete,
		"unassigned_retained":   pruneRes.UnassignedRetained,
		"affected_workspaces":   len(workspaceReports),
		"reclaimed_workspaces":  reclaimedWorkspaces,
		"workspace_reclamation": workspaceReports,
		"reclamation_failures":  countWorkspaceReclamationFailures(workspaceReports),
	}
	if *dryRun {
		out["runs_to_delete"] = pruneRes.RunsToDelete
	} else {
		out["deleted_runs"] = pruneRes.RunsDeleted
	}
	if n > 0 {
		out["before"] = cutHistory.Format(time.RFC3339)
	}
	if pruneRes.WALCheckpoint != "" {
		out["wal_checkpoint"] = pruneRes.WALCheckpoint
	}
	return writeJSON(stdout, out)
}

type workspaceReclamationReport struct {
	WorkspaceID string `json:"workspace_id"`
	Workspace   string `json:"workspace"`
	Snapshots   int    `json:"snapshots"`
	Objects     int64  `json:"objects"`
	Bytes       int64  `json:"bytes"`
	Error       string `json:"error,omitempty"`
}

func countWorkspaceReclamationFailures(reports []workspaceReclamationReport) int {
	count := 0
	for _, report := range reports {
		if report.Error != "" {
			count++
		}
	}
	return count
}

func cmdIsolation(stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	probe, err := program.Isolate(ctx)
	_ = writeJSON(stdout, probe)
	if err != nil || !probe.ProgrammaticEnabled {
		if err != nil {
			printCLIError(stderr, err)
		}
		return 1
	}
	return 0
}

func cmdProgram(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "check" {
		_, _ = fmt.Fprintln(stderr, "program check runs one pre-approved echo script in the worker")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	charge := &memoryCharge{b: domain.DefaultBudget()}
	grants := memoryGrants{items: []domain.Grant{{
		ID: "g_echo", Tool: "harness.echo", Op: "call", State: "active", RunID: "diag",
	}}}
	broker := tools.NewBroker(charge, grants)
	_ = broker.Register(tools.Spec{
		Name: "harness.echo", Description: "returns its arguments", Readonly: true, Idempotent: true, SideEffectClass: "none",
		Execute: func(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
			return args, nil
		},
	})
	res, err := program.Execute(ctx, program.Request{Script: `
def main():
    r = broker.invoke("harness.echo", {"ping": True})
    if not r["ok"]:
        return r
    return r["data"]
`}, func(ctx context.Context, tool string, args json.RawMessage) (bool, json.RawMessage, *domain.Error) {
		out, callErr := broker.Invoke(ctx, tools.Request{RunID: "diag", Tool: tool, Args: args})
		if callErr != nil {
			return false, nil, domain.E(domain.CodeToolError, callErr.Error())
		}
		if out.Error != nil {
			return false, out.Data, out.Error
		}
		return out.OK, out.Data, nil
	})
	_ = writeJSON(stdout, map[string]any{"ok": res.OK, "data": json.RawMessage(res.Data), "error": res.Error, "hash": res.Hash, "probe": res.Probe})
	if err != nil || !res.OK {
		if err != nil {
			printCLIError(stderr, err)
		}
		return 1
	}
	return 0
}

func cmdEval(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "compare" {
		return cmdEvalCompare(args[1:], stdout, stderr)
	}
	if len(args) == 0 || (args[0] != "run" && args[0] != "suite") {
		_, _ = fmt.Fprintln(stderr, "eval run --task TASK [--provider openai] | eval suite [--live] | eval compare BASELINE.json CURRENT.json")
		return 2
	}
	if args[0] == "suite" {
		return cmdEvalSuite(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	task := fs.String("task", "", "eval task id")
	customProvider := fs.String("custom-provider", "", "saved custom provider name or ID from compatible-providers.json")
	modelOverride := fs.String("model", "", "override model ID when running live eval")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *task == "" {
		_, _ = fmt.Fprintln(stderr, "--task is required")
		return 2
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	var prov provider.Provider
	if strings.TrimSpace(*customProvider) != "" {
		prov, err = resolveEvalCustomProvider(&cfg, strings.TrimSpace(*customProvider), strings.TrimSpace(*modelOverride))
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
	}
	if c.db == "" {
		cfg.DBPath = filepath.Join(os.TempDir(), "cloud-harness-eval.db")
	}
	ctx := context.Background()
	result, err := eval.Run(ctx, eval.Options{Task: *task, Config: cfg, Workspace: c.workspace, Provider: prov})
	_ = writeJSON(stdout, result)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	if !result.Pass {
		return 1
	}
	return 0
}

func cmdChat(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addCommon(fs)
	message := fs.String("message", "", "initial user message")
	session := fs.String("session", "", "session id")
	useWorktree := fs.Bool("worktree", false, "run each turn in a retained Git worktree isolated from the workspace")
	stream := fs.Bool("stream", true, "print model text as it is generated; --stream=false prints only each turn's final answer")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	initMsg := strings.TrimSpace(*message)
	if initMsg == "" && fs.NArg() > 0 {
		initMsg = strings.TrimSpace(strings.Join(fs.Args(), " "))
	}
	cfg, err := load(c, stderr)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	ctx, stop := runWorktreeContext(*useWorktree)
	defer stop()
	mgr, db, err := openRunManager(ctx, cfg, c.workspaceOrDot(), *useWorktree)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	mgr.EnableAutoMemory = true
	defer func() { _ = db.Close() }()
	defer mgr.Browser.Close()
	defer mgr.WaitMemoryReflection()
	defer func() { stopRuns(mgr, stderr) }()
	warnUntrusted(stderr, mgr.Workspace)
	mcpSet := startMCP(ctx, cfg, mgr, stderr)
	defer func() { _ = mcpSet.Close() }()
	if *stream {
		mgr.Stream = newCLIStream(stdout, mgr.Store)
	}
	return runChat(ctx, mgr, *session, initMsg, stdin, stdout, stderr)
}

func runChat(ctx context.Context, mgr *agent.Manager, sessionID, initialMessage string, stdin io.Reader, stdout, stderr io.Writer) int {
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	reader := bufio.NewReader(stdin)
	if sessionID == "" {
		ses, err := mgr.CreateSession(ctx)
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
		sessionID = ses.ID
		_, _ = fmt.Fprintf(stderr, "session_id: %s\n", sessionID)
	} else if _, err := mgr.Store.GetSession(ctx, sessionID); err != nil {
		now := time.Now().UTC()
		if cerr := mgr.Store.CreateSession(ctx, storage.Session{ID: sessionID, CreatedAt: now, UpdatedAt: now}); cerr != nil {
			printCLIError(stderr, err)
			return 1
		}
	}

	if initialMessage != "" {
		if strings.TrimSpace(initialMessage) == "/compact" {
			return runChatCompact(ctx, mgr, sessionID, stdout, stderr)
		}
		if handled, code := runChatSkillCommand(mgr.Workspace, initialMessage, stdout, stderr); handled {
			return code
		}
		_, code, _ := runChatTurn(ctx, mgr, sessionID, initialMessage, reader, stdout, stderr)
		return code
	}

	for {
		line, eof, err := readChatLine(reader)
		if err != nil {
			printCLIError(stderr, err)
			return 1
		}
		msg := strings.TrimSpace(line)
		if msg == "" {
			if eof {
				return 0
			}
			continue
		}
		if handled, _ := runChatSkillCommand(mgr.Workspace, msg, stdout, stderr); handled {
			continue
		}
		if msg == "/compact" {
			if code := runChatCompact(ctx, mgr, sessionID, stdout, stderr); code != 0 {
				return code
			}
			continue
		}
		_, code, stoppedOnEOF := runChatTurn(ctx, mgr, sessionID, msg, reader, stdout, stderr)
		if code != 0 || stoppedOnEOF || eof {
			return code
		}
	}
}

func runChatCompact(ctx context.Context, mgr *agent.Manager, sessionID string, stdout, stderr io.Writer) int {
	summary, err := mgr.CompactSessionWithJob(ctx, sessionID)
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	if summary != "" {
		_, _ = fmt.Fprintln(stdout, "session compacted")
	}
	return 0
}

func runChatTurn(ctx context.Context, mgr *agent.Manager, sessionID, message string, reader *bufio.Reader, stdout, stderr io.Writer) (storage.Run, int, bool) {
	userText, images, err := imageinput.ParseAndLoad(message, mgr.Workspace)
	if err != nil {
		printCLIError(stderr, err)
		return storage.Run{}, 1, false
	}
	run, err := mgr.RunMessageWithImages(ctx, sessionID, userText, images)
	if err != nil {
		printCLIError(stderr, err)
		return run, 1, false
	}
	for {
		run, err = pollRunState(ctx, mgr, run.ID, 5*time.Millisecond)
		if err != nil {
			printCLIError(stderr, err)
			return run, 1, false
		}
		if domain.TerminalRun(run.Status) {
			if run.FinalAnswer != "" && !answerStreamed(mgr, run.FinalAnswer) {
				_, _ = fmt.Fprintln(stdout, terminalText(run.FinalAnswer))
			}
			if run.Status == domain.RunFailed {
				if run.Error != nil {
					_, _ = fmt.Fprintln(stderr, run.Error)
				}
				return run, 1, false
			}
			return run, 0, false
		}
		if run.Status != domain.RunWaiting {
			continue
		}
		info, err := mgr.WaitInfo(ctx, run)
		if err != nil {
			printCLIError(stderr, err)
			return run, 1, false
		}
		switch run.WaitReason {
		case domain.WaitUser:
			question := info.Question
			if question == "" {
				question = "Input required:"
			}
			_, _ = fmt.Fprintln(stdout, terminalText(question))
			var answer string
			for {
				line, eof, rerr := readChatLine(reader)
				if rerr != nil {
					_, _ = fmt.Fprintln(stderr, rerr)
					return run, 1, false
				}
				answer = strings.TrimSpace(line)
				if answer != "" {
					break
				}
				if eof {
					return run, 0, true
				}
			}
			workspace := mgr.Workspace
			if run.WorktreePath != "" {
				workspace = run.WorktreePath
			}
			answerText, answerImages, err := imageinput.ParseAndLoad(answer, workspace)
			if err != nil {
				printCLIError(stderr, err)
				return run, 1, false
			}
			run, err = mgr.Resume(ctx, run.ID, agent.ResumeInput{Answer: answerText, Images: answerImages})
			if err != nil {
				printCLIError(stderr, err)
				return run, 1, false
			}
		case domain.WaitApproval:
			toolName := ""
			argsSummary := "{}"
			resources := "none"
			if info.PendingInvocation != nil {
				toolName = info.PendingInvocation.Tool
				if info.PendingInvocation.ArgsSummary != "" {
					argsSummary = info.PendingInvocation.ArgsSummary
				}
				if len(info.PendingInvocation.Resources) > 0 {
					resources = strings.Join(info.PendingInvocation.Resources, ", ")
				} else if info.PendingInvocation.ResourceScope != "" {
					resources = info.PendingInvocation.ResourceScope
				}
			}
			_, _ = fmt.Fprintf(stdout, "Approval required: tool=%s args=%s resources=%s\n", toolName, argsSummary, resources)
			if info.PendingInvocation != nil {
				for _, warning := range info.PendingInvocation.Warnings {
					_, _ = fmt.Fprintln(stdout, "!!! "+warning)
				}
			}
			var decision string
			for {
				_, _ = fmt.Fprint(stdout, "Approve? [y/n]: ")
				line, eof, rerr := readChatLine(reader)
				if rerr != nil {
					_, _ = fmt.Fprintln(stderr, rerr)
					return run, 1, false
				}
				if d, ok := parseApprovalDecision(line); ok {
					decision = d
					break
				}
				if eof {
					return run, 0, true
				}
			}
			run, err = mgr.Resume(ctx, run.ID, agent.ResumeInput{Decision: decision})
			if err != nil {
				printCLIError(stderr, err)
				return run, 1, false
			}
		default:
			_, _ = fmt.Fprintf(stdout, "run %s waiting (%s)\n", run.ID, run.WaitReason)
			return run, 0, true
		}
	}
}

func pollRunState(ctx context.Context, mgr *agent.Manager, runID string, interval time.Duration) (storage.Run, error) {
	if interval <= 0 {
		interval = 5 * time.Millisecond
	}
	for {
		run, err := mgr.Store.GetRun(ctx, runID)
		if err != nil {
			return storage.Run{}, err
		}
		if run.Status != domain.RunRunning {
			return run, nil
		}
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		case <-time.After(interval):
		}
	}
}

func readChatLine(r *bufio.Reader) (string, bool, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) {
			if len(line) == 0 {
				return "", true, nil
			}
			return strings.TrimRight(line, "\r\n"), false, nil
		}
		return "", false, err
	}
	return strings.TrimRight(line, "\r\n"), false, nil
}

func parseApprovalDecision(input string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(input)) {
	case "y", "yes", "approve":
		return "approve", true
	case "n", "no", "deny":
		return "deny", true
	default:
		return "", false
	}
}

type memoryCharge struct{ b domain.Budget }

func (m *memoryCharge) Charge(context.Context, string, domain.ChargeKind, int) error {
	next, err := m.b.Charge(domain.ChargeTool, 1)
	if err != nil {
		return err
	}
	m.b = next
	return nil
}

type memoryGrants struct{ items []domain.Grant }

func (m memoryGrants) ListGrants(context.Context, string, string, time.Time) ([]domain.Grant, error) {
	return m.items, nil
}

func writeJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

// customModelProvider adapts the saved protocol; req.Model supplies each selection.
func customModelProvider(custom config.CustomProvider) provider.Provider {
	thinking := map[string]string{}
	metadata := map[string]modelconfig.Model{}
	for _, model := range custom.Catalog {
		metadata[model.ID] = model
		thinking[model.ID] = model.Thinking
	}
	base := strings.TrimRight(custom.BaseURL, "/")
	if custom.Protocol == "anthropic" {
		return &provider.Anthropic{BaseURL: strings.TrimSuffix(base, "/v1"), APIKey: custom.APIKey, Model: custom.Model, CapabilityID: "custom:" + custom.ID, Thinking: thinking, ModelMetadata: metadata}
	}
	if custom.Protocol == "gemini" {
		base += "/openai"
	}
	return &provider.OpenAICompatible{BaseURL: base, APIKey: custom.APIKey, Model: custom.Model, Protocol: custom.Protocol, CapabilityID: "custom:" + custom.ID, Thinking: thinking, ModelMetadata: metadata}
}

func resolveEvalCustomProvider(cfg *config.Config, nameOrID, modelOverride string) (provider.Provider, error) {
	store, err := config.NewCustomProviderStore()
	if err != nil {
		return nil, err
	}
	var custom config.CustomProvider
	if got, err := store.Get(nameOrID); err == nil {
		custom = got
	} else {
		list, listErr := store.List()
		if listErr != nil {
			return nil, listErr
		}
		var matchID string
		for _, item := range list {
			if strings.EqualFold(strings.TrimSpace(item.Name), nameOrID) {
				matchID = item.ID
				break
			}
		}
		if matchID == "" {
			return nil, fmt.Errorf("custom provider %q not found", nameOrID)
		}
		custom, err = store.Get(matchID)
		if err != nil {
			return nil, err
		}
	}
	if modelOverride != "" {
		custom.Model = modelOverride
	}
	base := strings.TrimRight(custom.BaseURL, "/")
	switch custom.Protocol {
	case "anthropic":
		cfg.Provider = "anthropic"
		cfg.AnthropicBaseURL = strings.TrimSuffix(base, "/v1")
		cfg.AnthropicAPIKey = custom.APIKey
		cfg.AnthropicModel = custom.Model
	case "gemini":
		cfg.Provider = "openai"
		cfg.OpenAIBaseURL = base + "/openai"
		cfg.OpenAIAPIKey = custom.APIKey
		cfg.OpenAIModel = custom.Model
	default:
		cfg.Provider = "openai"
		cfg.OpenAIBaseURL = base
		cfg.OpenAIAPIKey = custom.APIKey
		cfg.OpenAIModel = custom.Model
	}
	prov := customModelProvider(custom)
	catalog := provider.NewModelsDev(store.Directory)
	provider.SetModelCatalog(prov, catalog)
	return prov, nil
}
