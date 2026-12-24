// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"time"

	lib "github.com/bborbe/agent"
	boltkv "github.com/bborbe/boltkv"
	"github.com/bborbe/cqrs/base"
	"github.com/bborbe/cqrs/cdb"
	cqrsiam "github.com/bborbe/cqrs/iam"
	"github.com/bborbe/errors"
	libhttp "github.com/bborbe/http"
	libkafka "github.com/bborbe/kafka"
	"github.com/bborbe/log"
	libmetrics "github.com/bborbe/metrics"
	notifcmd "github.com/bborbe/notification/command/notification"
	"github.com/bborbe/run"
	libsentry "github.com/bborbe/sentry"
	"github.com/bborbe/service"
	libtime "github.com/bborbe/time"
	"github.com/golang/glog"
	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	bolt "go.etcd.io/bbolt"

	"github.com/bborbe/agent-task-controller/pkg/command"
	"github.com/bborbe/agent-task-controller/pkg/factory"
	"github.com/bborbe/agent-task-controller/pkg/lock"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
	"github.com/bborbe/agent-task-controller/pkg/prcomment"
	"github.com/bborbe/agent-task-controller/pkg/publisher"
	"github.com/bborbe/agent-task-controller/pkg/redrive"
	"github.com/bborbe/agent-task-controller/pkg/result"
	"github.com/bborbe/agent-task-controller/pkg/routing"
	"github.com/bborbe/agent-task-controller/pkg/scanner"
	pkgsync "github.com/bborbe/agent-task-controller/pkg/sync"
	"github.com/bborbe/agent-task-controller/pkg/vaultapi"
)

const githubAPIBaseURL = "https://api.github.com"

// wrapRetryTransport returns client with its transport wrapped in the shared
// rate-limit retry round tripper. A nil transport becomes http.DefaultTransport
// first, so the wrap cannot panic on the first request. MaxWait bounds one
// wait, not the call: MaxAttempts (default 5) multiplies it, and one second
// keeps the worst case short.
func wrapRetryTransport(client *http.Client, hosts []string) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = libhttp.NewRoundTripperRetryWithBackoff(
		base,
		libhttp.RetryBackoffOptions{
			RetryHosts: hosts,
			MaxWait:    1 * time.Second,
		},
	)
	return client
}

// metricsInterval is the fixed cadence of the task-age and open-task-census
// recompute. It is a package constant, not configuration: a knob that could widen
// or disable it would be an opt-out on the shipped behaviour.
//
// It was 60s while the two instruments recomputed in independent passes, each
// listing the vault and reading every task over the vault API — ~730 typed
// reads per second on the openclaw vault's ~22,000 task files
// (measured 2026-11-03). One pass now publishes both, and 5m cuts the remaining
// rate a further fivefold.
//
// The freshness the alerts need is unchanged: TaskAge is `for: 15m` against a
// 604800 s (7-day) threshold, and UnreachablePhase joins a gauge whose values
// change on task transitions, not on the second. Both are level alerts over
// gauges that persist between recomputes, so a longer cadence delays a value's
// refresh without ever blanking a series.
const metricsInterval = 5 * time.Minute

func main() {
	app := &application{}
	os.Exit(service.Main(context.Background(), app, &app.SentryDSN, &app.SentryProxy))
}

type application struct {
	SentryDSN                string            `required:"true"  arg:"sentry-dsn"                  env:"SENTRY_DSN"                  usage:"SentryDSN"                                                                                                                                                                                                                                                        display:"length"`
	SentryProxy              string            `required:"false" arg:"sentry-proxy"                env:"SENTRY_PROXY"                usage:"Sentry Proxy"`
	Listen                   string            `required:"true"  arg:"listen"                      env:"LISTEN"                      usage:"address to listen to"`
	KafkaBrokers             string            `required:"true"  arg:"kafka-brokers"               env:"KAFKA_BROKERS"               usage:"comma-separated Kafka broker addresses"`
	Branch                   base.Branch       `required:"true"  arg:"branch"                      env:"BRANCH"                      usage:"Kafka topic prefix branch (develop/live)"`
	TopicPrefix              base.TopicPrefix  `required:"false" arg:"topic-prefix"                env:"TOPIC_PREFIX"                usage:"Explicit Kafka topic prefix; empty means unprefixed topics"`
	PollInterval             time.Duration     `required:"false" arg:"poll-interval"               env:"POLL_INTERVAL"               usage:"vault polling interval; 0 disables the periodic scan, leaving the scan trigger-only"                                                                                                                                                                                               default:"60s"`
	TaskDir                  string            `required:"true"  arg:"task-dir"                    env:"TASK_DIR"                    usage:"task directory within vault (per-vault convention: openclaw=tasks, personal=24 Tasks)"`
	DataDir                  string            `required:"true"  arg:"data-dir"                    env:"DATA_DIR"                    usage:"persistent directory for the BoltDB store: consumer offsets AND the parked commands that a transiently failing create-task is re-driven from, so it must survive a pod restart"`
	NoSync                   bool              `required:"false" arg:"no-sync"                     env:"NO_SYNC"                     usage:"disable BoltDB fsync (for testing only)"`
	VaultAPIURL              string            `required:"false" arg:"vault-api-url"               env:"VAULT_API_URL"               usage:"vault-api base URL; the typed surface the executors address tasks through. REQUIRED for any command ported to it, which fails closed at construction rather than falling back to a path-addressed write"`
	GatewaySecret            string            `required:"false" arg:"gateway-secret"              env:"GATEWAY_SECRET"              usage:"shared secret for git-rest gateway auth (sent as X-Gateway-Secret header)"                                                                                                                                                                                        display:"length" default:""`
	ReadbackRef              string            `required:"false" arg:"readback-ref"                env:"READBACK_REF"                usage:"git ref the post-write readback reads, so a success is verified against the committed history rather than the working tree; origin/HEAD names the vault's default branch (origin/main or origin/master) so one value is correct for every vault"                                   default:"origin/HEAD"`
	BuildGitVersion          string            `required:"false" arg:"build-git-version"           env:"BUILD_GIT_VERSION"           usage:"Build Git version (git describe --tags --always --dirty)"                                                                                                                                                                                                                          default:"dev"`
	BuildGitCommit           string            `required:"false" arg:"build-git-commit"            env:"BUILD_GIT_COMMIT"            usage:"Build Git commit hash"                                                                                                                                                                                                                                                             default:"none"`
	BuildDate                *libtime.DateTime `required:"false" arg:"build-date"                  env:"BUILD_DATE"                  usage:"Build timestamp (RFC3339)"`
	VaultName                string            `required:"true"  arg:"vault-name"                  env:"VAULT_NAME"                  usage:"vault slug this controller serves (e.g. openclaw, personal); legacy empty targetVault defaults to openclaw"`
	AutoInjectTaskIdentifier string            `required:"true"  arg:"auto-inject-task-identifier" env:"AUTO_INJECT_TASK_IDENTIFIER" usage:"allow this replica to backfill missing/invalid task_identifier fields (set true on exactly one replica per shared vault; false on all others); required"`
	GitHubToken              string            `required:"false" arg:"github-token"                env:"GITHUB_TOKEN"                usage:"GitHub token with pull-requests:write scope for posting planning-retry COMMENT reviews; empty disables the comment (frontmatter escalation still fires)"                                                                                                          display:"length" default:""`
	SupersedeLookback        int               `required:"false" arg:"supersede-lookback"          env:"SUPERSEDE_LOOKBACK"          usage:"max number of most-recent prior same-schedule instances the auto-supersede scan inspects per materialize (look-back bound); older priors are left open by design"                                                                                                                  default:"7"`
	CommandBatchSize         int               `required:"false" arg:"command-batch-size"          env:"COMMAND_BATCH_SIZE"          usage:"max command messages sharing one libkv.Tx per batch; 1 reproduces the per-message BoltDB transaction cost"                                                                                                                                                                         default:"100"`
	HumanAssignees           string            `required:"false" arg:"human-assignees"             env:"HUMAN_ASSIGNEES"             usage:"comma-separated assignee values that name a human owner. A human_review record already carrying one keeps it; every other assignee is cleared as before. Empty (the default) retains nothing — every human_review record is cleared — and logs a startup warning"                  default:""`
	RedriveEnabled           bool              `required:"false" arg:"redrive-enabled"             env:"REDRIVE_ENABLED"             usage:"enable the re-drive sweep that force re-publishes TaskUpdated for eligible never-spawned tasks"                                                                                                                                                                                    default:"true"`
	RedriveInterval          time.Duration     `required:"false" arg:"redrive-interval"            env:"REDRIVE_INTERVAL"            usage:"interval between re-drive sweeps; 0 disables the sweep"                                                                                                                                                                                                                            default:"15m"`
	LockEnabled              bool              `required:"false" arg:"lock-enabled"                env:"LOCK_ENABLED"                usage:"Check the task-file lock before the planning-retry escalation; off disables the check and the retry"                                                                                                                                                                               default:"false"`
}

//nolint:funlen // +6 lines from spec-043 metrics.New() passed to scanner + sync loop, +3 lines from spec-016 hoisting the single vaultScanner instance and threading it to the sync loop, result writer and command consumer; extraction would split tightly-coupled wiring.
func (a *application) Run(ctx context.Context, sentryClient libsentry.Client) error {
	if err := routing.ValidateVaultName(ctx, a.VaultName); err != nil {
		return err
	}
	autoInject, err := strconv.ParseBool(a.AutoInjectTaskIdentifier)
	if err != nil {
		return errors.Errorf(
			ctx,
			"AUTO_INJECT_TASK_IDENTIFIER must be parseable as bool (true/false), got %q",
			a.AutoInjectTaskIdentifier,
		)
	}
	if a.SupersedeLookback < 1 {
		return errors.Errorf(ctx, "SUPERSEDE_LOOKBACK must be >= 1, got %d", a.SupersedeLookback)
	}
	if a.CommandBatchSize < 1 {
		return errors.Errorf(ctx, "COMMAND_BATCH_SIZE must be >= 1, got %d", a.CommandBatchSize)
	}
	humanAssignees := result.ParseHumanAssignees(a.HumanAssignees)
	// Log the EFFECTIVE set, not the raw value: an unconfigured or mistyped set is
	// otherwise only visible later, as human_review records that lost their owner.
	// Clearing is the safe direction for the board and the unsafe one for the human,
	// so an empty set is a warning rather than a silent default.
	if humanAssignees.IsEmpty() {
		glog.Warningf(
			"HUMAN_ASSIGNEES parsed to an empty set (raw value %q): every human_review "+
				"record has its assignee cleared, so a record parked there belongs to no "+
				"human's queue",
			a.HumanAssignees,
		)
	} else {
		glog.V(1).Infof("HUMAN_ASSIGNEES effective set: %q", humanAssignees.Names())
	}
	libmetrics.NewBuildInfoMetrics().SetBuildInfo(a.BuildGitVersion, a.BuildGitCommit, a.BuildDate)
	glog.V(1).
		Infof("agent-task-controller started version=%s commit=%s", a.BuildGitVersion, a.BuildGitCommit)

	// The clone is gone: vault-api owns the working copy and commits every write,
	// so there is no cold start to outlast and nothing to ensure before the router
	// is built. Readiness reflects vault-api instead (see createHTTPServer).

	// The typed surface. A command ported to it has no path-addressed fallback,
	// so an unset URL fails here rather than silently writing through git-rest.
	if a.VaultAPIURL == "" {
		return errors.Errorf(ctx, "VAULT_API_URL is required")
	}
	vaultClient := vaultapi.NewClient(a.VaultAPIURL, a.GatewaySecret, "agent-task-controller")
	glog.V(1).Infof("using vault-api at %s", a.VaultAPIURL)
	var lockClient lock.Client
	if a.LockEnabled {
		lockClient = lock.NewClient(a.VaultAPIURL, a.GatewaySecret, "agent-task-controller")
	}

	syncProducer, err := libkafka.NewSyncProducer(
		ctx,
		libkafka.ParseBrokersFromString(a.KafkaBrokers),
	)
	if err != nil {
		return errors.Wrapf(ctx, err, "create kafka sync producer")
	}
	defer syncProducer.Close()

	eventObjectSender := cdb.NewEventObjectSender(
		libkafka.NewJSONSender(syncProducer, log.DefaultSamplerFactory),
		a.TopicPrefix,
		log.DefaultSamplerFactory,
	)

	currentDateTime := libtime.NewCurrentDateTime()

	prCommenter := prcomment.NewPRCommenter(
		wrapRetryTransport(&http.Client{Timeout: 30 * time.Second}, []string{"api.github.com"}),
		githubAPIBaseURL,
		a.GitHubToken,
	)

	var boltOptions []boltkv.ChangeOptions
	if a.NoSync {
		boltOptions = append(boltOptions, func(opts *bolt.Options) {
			opts.NoSync = true
		})
	}
	db, err := boltkv.OpenDir(ctx, a.DataDir, boltOptions...)
	if err != nil {
		return errors.Wrapf(ctx, err, "open boltkv dir %s", a.DataDir)
	}
	defer db.Close()

	trigger := make(chan struct{}, 1)
	vaultScanner := a.createVaultScanner(
		vaultClient,
		trigger,
		autoInject,
		scanner.NewVaultScanner,
		scanner.WithHashStore(scanner.NewKVHashStore(db, scanner.HashFormat)),
	)
	taskPublisher := publisher.NewTaskPublisher(
		eventObjectSender,
		lib.TaskV1SchemaID,
		currentDateTime,
		a.VaultName,
	)
	syncLoop := pkgsync.NewSyncLoop(
		vaultScanner,
		taskPublisher,
		trigger,
		metrics.New(),
	)

	redriveSweep := redrive.NewRedriveSweep(
		vaultClient,
		taskPublisher,
		a.TaskDir,
		a.Branch,
		a.RedriveInterval,
		currentDateTime,
		metrics.New(),
	)

	saramaClientProvider, err := libkafka.NewSaramaClientProviderByType(
		ctx,
		libkafka.SaramaClientProviderTypeReused,
		libkafka.ParseBrokersFromString(a.KafkaBrokers),
	)
	if err != nil {
		return errors.Wrapf(ctx, err, "create sarama client provider")
	}
	defer saramaClientProvider.Close()

	// Publishes agent escalations into the shared notification core. No permission
	// gates this path — the core's IAM covers domain operations and channel sends,
	// not notification publishing — so the initiator name is for traceability only.
	// No Target is ever set: the deployed routing table owns the channel decision.
	notificationSender := notifcmd.NewNotificationPublishCommandSender(
		base.NewCommandCreator(base.RequestIDChannel(ctx)),
		cdb.NewCommandObjectSender(
			syncProducer,
			a.TopicPrefix,
			log.DefaultSamplerFactory,
		),
		cqrsiam.Initiator("agent-task-controller"),
	)

	resultWriter := result.NewResultWriter(
		vaultClient,
		a.TaskDir,
		a.VaultName,
		currentDateTime,
		metrics.New(),
		libtime.NewWaiterDuration(),
		notificationSender,
		vaultScanner,
		humanAssignees,
		result.WithKeptStatePublisher(taskPublisher),
	)
	// The readback verifier is built once and shared: both write executors record
	// expectations into it, and its Run loop is one more component. It is the only
	// place that answers "did the record move after the command reported success",
	// and its counter is what makes a non-landing write observable at all — the
	// command's own success result cannot express it.
	writeVerifier := command.NewWriteVerifier(
		vaultClient,
		metrics.New(),
		currentDateTime,
		0, // default interval
		0, // default deadline
		a.ReadbackRef,
	)
	commandConsumer, parkRedriver, retryGate := factory.CreateCommandConsumer(
		saramaClientProvider,
		syncProducer,
		db,
		libkafka.BatchSize(a.CommandBatchSize),
		a.TopicPrefix,
		resultWriter,
		vaultScanner,
		vaultClient,
		a.TaskDir,
		a.VaultName,
		currentDateTime,
		a.SupersedeLookback,
		prCommenter,
		metrics.New(),
		humanAssignees,
		writeVerifier,
		lockClient,
		a.LockEnabled,
	)

	components := []run.Func{
		syncLoop.Run,
		commandConsumer,
		// Re-drives the commands the consumer parked because the vault could not
		// answer, so a transient vault-api failure costs a delay instead of the
		// command.
		parkRedriver,
		writeVerifier.Run,
		a.createHTTPServer(syncLoop, vaultClient),
	}
	if a.RedriveEnabled && a.RedriveInterval > 0 {
		components = append(components, redriveSweep.Run)
	}
	if a.LockEnabled {
		interval := a.lockRetryInterval()
		components = append(components, func(ctx context.Context) error {
			return retryGate.RunRetryLoop(ctx, interval)
		})
	}
	return service.Run(ctx, components...)
}

// lockRetryInterval is the periodic cycle the bounded lock-check retry rides:
// the poll interval when the scanner polls, else the metrics ticker cadence.
func (a *application) lockRetryInterval() time.Duration {
	if a.PollInterval > 0 {
		return a.PollInterval
	}
	return metricsInterval
}

// vaultScannerConstructor is the scanner constructor's signature. It is a
// parameter of createVaultScanner so the wiring can be exercised without
// running Run.
type vaultScannerConstructor func(
	client vaultapi.Client,
	taskDir string,
	pollInterval time.Duration,
	trigger <-chan struct{},
	m metrics.Metrics,
	autoInject bool,
	vaultName string,
	metricsInterval time.Duration,
	opts ...scanner.VaultScannerOption,
) scanner.VaultScanner

// createVaultScanner builds the process's single VaultScanner. The constructor is
// injected so a test can record the arguments this wiring passes.
func (a *application) createVaultScanner(
	client vaultapi.Client,
	trigger chan struct{},
	autoInject bool,
	constructor vaultScannerConstructor,
	opts ...scanner.VaultScannerOption,
) scanner.VaultScanner {
	return constructor(
		client,
		a.TaskDir,
		a.PollInterval,
		trigger,
		metrics.New(),
		autoInject,
		a.VaultName,
		metricsInterval,
		opts...,
	)
}

func (a *application) createHTTPServer(
	syncLoop pkgsync.SyncLoop,
	vaultClient vaultapi.Client,
) run.Func {
	return func(ctx context.Context) error {
		router := mux.NewRouter()
		router.Path("/healthz").Handler(libhttp.NewPrintHandler("OK"))
		router.Path("/readiness").HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			// The controller's dependency is vault-api now. A narrow listing is the
			// cheapest probe the typed surface offers; a dedicated readiness route
			// would be cheaper still and is worth adding when the probe cost shows.
			if _, err := vaultClient.ListTasks(
				req.Context(), vaultapi.Filter{Status: "in_progress"},
			); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("vault-api not ready"))
				return
			}
			_, _ = w.Write([]byte("OK"))
		})
		router.Path("/metrics").Handler(promhttp.Handler())
		router.Path("/setloglevel/{level}").
			Handler(log.NewSetLoglevelHandler(ctx, log.NewLogLevelSetter(2, 5*time.Minute)))
		router.Path("/trigger").HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
			syncLoop.Trigger()
			glog.V(2).Infof("trigger fired via HTTP")
			_, _ = resp.Write([]byte("trigger fired"))
		})

		glog.V(2).Infof("starting http server listen on %s", a.Listen)
		return libhttp.NewServer(
			a.Listen,
			router,
		).Run(ctx)
	}
}
