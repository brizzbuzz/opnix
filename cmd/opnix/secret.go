package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/brizzbuzz/opnix/internal/config"
	"github.com/brizzbuzz/opnix/internal/errors"
	"github.com/brizzbuzz/opnix/internal/onepass"
	"github.com/brizzbuzz/opnix/internal/secrets"
	"github.com/brizzbuzz/opnix/internal/status"
	"github.com/brizzbuzz/opnix/internal/systemd"
)

const defaultTokenPath = "/etc/opnix-token"

type secretProcessor interface {
	ProcessContext(context.Context, *config.Config) (*secrets.ProcessResult, error)
}

type systemdManager interface {
	ApplyOutputChanges([]systemd.Output) (systemd.Outcome, error)
}

type secretCommand struct {
	fs         *flag.FlagSet
	configFile string
	outputDir  string
	tokenFile  string
	statusDir  string
	lockFile   string
	timeout    time.Duration
	now        func() time.Time

	loadConfig       func(string) (*config.Config, error)
	newClient        func(context.Context, string) (secrets.SecretClient, error)
	processorFactory func(secrets.SecretClient, string) secretProcessor
	systemdFactory   func(config.SystemdIntegration) (systemdManager, error)
}

func newSecretCommand() *secretCommand {
	sc := &secretCommand{
		now: time.Now,
		fs:  commandFlags("secret", "secret [options]"),
	}

	sc.fs.StringVar(&sc.configFile, "config", "secrets.json", "Path to secrets configuration file")
	sc.fs.StringVar(&sc.outputDir, "output", "secrets", "Directory to store retrieved secrets")
	sc.fs.DurationVar(&sc.timeout, "timeout", 5*time.Minute, "Provider timeout for this refresh (0 disables)")
	sc.fs.StringVar(&sc.statusDir, "status-dir", "", "Record a private refresh snapshot for this scope")
	sc.fs.StringVar(&sc.tokenFile, "token-file", defaultTokenPath, "Path to file containing 1Password service account token")

	sc.loadConfig = config.Load
	sc.newClient = func(ctx context.Context, path string) (secrets.SecretClient, error) {
		return onepass.NewClientContext(ctx, path)
	}
	sc.processorFactory = func(client secrets.SecretClient, outputDir string) secretProcessor {
		return secrets.NewProcessor(client, outputDir)
	}
	sc.systemdFactory = func(cfg config.SystemdIntegration) (systemdManager, error) {
		return systemd.NewManager(cfg)
	}

	return sc
}

func (s *secretCommand) Name() string { return s.fs.Name() }

func (s *secretCommand) Init(args []string) error {
	if err := s.fs.Parse(args); err != nil {
		return err
	}
	if s.timeout < 0 {
		return fmt.Errorf("--timeout must be non-negative")
	}
	return nil
}

func (s *secretCommand) Run() error {
	wait, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	lock, err := acquireRefreshLock(wait, s.lockFile)
	cancel()
	if err == context.DeadlineExceeded {
		return fmt.Errorf("refresh=failed failure=lock_timeout; another refresh is running")
	}
	if err != nil {
		return fmt.Errorf("refresh=failed failure=lock; check lock ownership and permissions")
	}
	defer func() { _ = lock.Close() }()

	report := refreshReport{outcome: status.Failed}
	err = s.refresh(&report)
	if s.statusDir != "" {
		if saveErr := status.Save(s.statusDir, s.now(), report.outcome, report.pending); saveErr != nil {
			fmt.Fprintln(os.Stderr, "WARNING: status not recorded; check directory privacy and record integrity")
		}
	}
	return err
}

func (s *secretCommand) refresh(report *refreshReport) error {
	cfg, err := s.loadConfig(s.configFile)
	if err != nil {
		return fmt.Errorf("refresh=failed failure=configuration; check configuration access and declarations")
	}
	report.requested = len(cfg.Secrets) + len(cfg.Templates)
	ctx := context.Background()
	if s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	client, err := s.newClient(ctx, s.tokenFile)
	if ctx.Err() != nil {
		return report.failure("timeout", ctx.Err())
	}
	if err != nil {
		if access, ok := err.(*errors.OpnixError); ok && access.Component == "authentication" {
			reason := "token file unreadable"
			switch {
			case os.IsNotExist(access.Cause):
				reason = "token file missing"
			case s.tokenFile == "":
				reason = "no token configured"
			case access.Cause == nil:
				reason = "token file empty"
			}
			report.outcome = status.Skipped
			files := secrets.InspectOutputs(cfg, s.outputDir)
			return fmt.Errorf("refresh skipped: %s; outputs: present=%d missing=%d unknown=%d (contents and freshness not verified)", reason, files.Present, files.Missing, files.Unknown)
		}
		return report.failure("client", err)
	}

	result, err := s.processorFactory(client, s.outputDir).ProcessContext(ctx, cfg)
	if err != nil {
		if err == context.DeadlineExceeded {
			return report.failure("timeout", err)
		}
		if publication, ok := err.(*secrets.PublicationError); ok {
			report.published = publication.Completed
			return report.failure("publication", err)
		}
		switch errors.ExitCode(err) {
		case errors.ExitCodeMissingReference:
			return report.failure("reference", err)
		case errors.ExitCodeRateLimited:
			return report.failure("rate_limit", err)
		}
		return report.failure("processing", err)
	}
	report.published = result.ProcessedCount + len(result.Templates)
	if cfg.SystemdIntegration.Enable {
		manager, err := s.systemdFactory(cfg.SystemdIntegration)
		if err != nil {
			if err == systemd.ErrInvalidState {
				return report.failure("invalid_change_state", err)
			}
			return report.failure("systemd_init", err)
		}
		outputs := systemd.SecretOutputs(cfg.Secrets, result.SecretPaths)
		for _, template := range result.Templates {
			outputs = append(outputs, systemd.Output{Name: "template:" + template.Name, Path: template.Path, Services: template.Services})
		}
		report.services, err = manager.ApplyOutputChanges(outputs)
		if err != nil {
			report.pending = &report.services.Pending
			return report.failure("systemd", err)
		}
	}
	report.pending = &report.services.Pending
	o := report.services
	if o.Pending+o.ObservationErrors+o.StatusErrors+o.DispatchErrors+o.SaveErrors > 0 {
		report.outcome = status.Partial
		fmt.Fprintln(os.Stderr, "WARNING: refresh=partial", report)
	} else {
		report.outcome = status.Complete
		fmt.Fprintln(os.Stderr, "INFO: refresh=complete", report)
	}
	return nil
}

type refreshReport struct {
	outcome              status.Outcome
	pending              *int
	requested, published int
	services             systemd.Outcome
}

func (r refreshReport) String() string {
	o := r.services
	return fmt.Sprintf("requested=%d published=%d accepted=%d pending=%d recovery=%d observation_errors=%d status_errors=%d dispatch_errors=%d save_errors=%d",
		r.requested, r.published, o.Accepted, o.Pending, o.Recovery, o.ObservationErrors, o.StatusErrors, o.DispatchErrors, o.SaveErrors)
}

// Keep the exit code, never the underlying provider, filesystem or service error.
func (r refreshReport) failure(class string, err error) error {
	return refreshFailure{fmt.Sprintf("refresh=failed failure=%s %s", class, r), errors.ExitCode(err)}
}

type refreshFailure struct {
	message string
	code    int
}

func (f refreshFailure) Error() string { return f.message }
func (f refreshFailure) ExitCode() int { return f.code }
