package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/tschleining/rackos/internal/agent/client"
	"github.com/tschleining/rackos/internal/agent/state"
)

const version = "0.1.0-dev"

func main() {
	logger := slog.New(
		slog.NewTextHandler(
			os.Stderr,
			&slog.HandlerOptions{
				Level: slog.LevelInfo,
			},
		),
	)

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	err := run(
		ctx,
		os.Args[1:],
		os.Stdin,
		os.Stdout,
		logger,
	)

	if err != nil {
		logger.Error(
			"RackOS agent failed",
			"error", err.Error(),
		)
		stop()
		os.Exit(1)
	}
}

func run(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout io.Writer,
	logger *slog.Logger,
) error {
	if len(args) == 0 ||
		args[0] == "help" ||
		args[0] == "--help" ||
		args[0] == "-h" {
		printUsage(stdout)
		return nil
	}

	if args[0] == "version" || args[0] == "--version" {
		fmt.Fprintln(stdout, version)
		return nil
	}

	command := args[0]

	if command == "inventory" {
		if len(args) == 2 &&
			(args[1] == "--help" || args[1] == "-h") {
			fmt.Fprintln(stdout, "Usage: rackos-agent inventory")
			fmt.Fprintln(stdout)
			fmt.Fprintln(stdout, "Collect local system and hardware inventory.")
			return nil
		}

		if len(args) != 1 {
			return errors.New(
				"inventory does not accept arguments",
			)
		}

		return runInventory(ctx, stdout)
	}

	if command == "metrics" {
		if len(args) == 2 &&
			(args[1] == "--help" || args[1] == "-h") {
			fmt.Fprintln(stdout, "Usage: rackos-agent metrics")
			fmt.Fprintln(stdout)
			fmt.Fprintln(stdout, "Collect local system performance metrics.")
			fmt.Fprintln(stdout)
			fmt.Fprintln(stdout, "Measurements:")
			fmt.Fprintln(stdout, "  CPU utilization")
			fmt.Fprintln(stdout, "  Memory utilization")
			fmt.Fprintln(stdout, "  Mounted filesystem capacity")
			fmt.Fprintln(stdout, "  Cumulative disk I/O counters")
			fmt.Fprintln(stdout, "  Disk throughput and operations per second")
			fmt.Fprintln(stdout, "  Network interface metadata and link speeds")
			fmt.Fprintln(stdout, "  Cumulative network activity counters")
			fmt.Fprintln(stdout, "  Network throughput and packets per second")

			return nil
		}

		return runMetrics(ctx, args[1:], stdout)
	}

	if command == "enroll-discard" {
		return runEnrollmentDiscard(
			ctx,
			args[1:],
			stdout,
			logger,
		)
	}

	if command != "enroll" && command != "run" {
		return errors.New(
			"unknown command; run rackos-agent help",
		)
	}

	defaultDir, err := state.DefaultDir()
	if err != nil {
		return err
	}

	flags := flag.NewFlagSet(
		command,
		flag.ContinueOnError,
	)

	stateDir := flags.String(
		"state-dir",
		defaultDir,
		"agent state directory",
	)

	var address *string
	var caPath *string
	var resume *bool
	var debug *bool

	switch command {
	case "enroll":
		address = flags.String(
			"address",
			"127.0.0.1:50051",
			"RackOS appliance address",
		)

		caPath = flags.String(
			"ca",
			"",
			"trusted appliance CA certificate",
		)

		resume = flags.Bool(
			"resume",
			false,
			"resume an existing pending enrollment",
		)

	case "run":
		debug = flags.Bool(
			"debug",
			false,
			"enable debug logging",
		)

		address = flags.String(
			"address",
			"",
			"override the stored appliance address",
		)
	}

	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}

		return err
	}

	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}

	switch command {
	case "enroll":
		if *resume {
			var conflictingFlag bool

			flags.Visit(func(f *flag.Flag) {
				if f.Name == "address" ||
					f.Name == "ca" {
					conflictingFlag = true
				}
			})

			if conflictingFlag {
				return errors.New(
					"--resume cannot be combined with --address or --ca",
				)
			}
		}

		return enroll(
			ctx,
			*stateDir,
			*address,
			*caPath,
			*resume,
			stdin,
			logger,
		)

	case "run":
		if *debug {
			logger = slog.New(
				slog.NewTextHandler(
					os.Stderr,
					&slog.HandlerOptions{
						Level: slog.LevelDebug,
					},
				),
			)
		}

		return runAgent(
			ctx,
			*stateDir,
			*address,
			logger,
		)
	}

	return nil
}

func runAgent(
	ctx context.Context,
	stateDir string,
	addressOverride string,
	logger *slog.Logger,
) error {
	saved, err := loadMonitoringState(
		stateDir,
	)

	if err != nil {
		return err
	}

	release, err := state.LockEnrollment(
		stateDir,
	)

	if err != nil {
		return err
	}

	defer func() {
		_ = release()
	}()

	// Revalidate the stored enrollment after
	// acquiring exclusive lifecycle ownership.
	current, err := state.Load(stateDir)

	if err != nil {
		return err
	}

	if current != saved {
		return errors.New(
			"agent identity changed during startup",
		)
	}

	address := saved.ApplianceAddress

	if addressOverride != "" {
		address = addressOverride
	}

	logger.Info(
		"RackOS agent started",
		"version", version,
		"device_id", saved.DeviceID,
		"installation_id", saved.InstallationID,
		"appliance", address,
	)

	err = client.RunWithCertificates(
		ctx,
		stateDir,
		address,
		saved,
		logger,
	)

	if err != nil {
		return err
	}

	logger.Info("RackOS agent stopped")

	return nil
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `RackOS monitoring agent

Usage:
  rackos-agent help
  rackos-agent version
  rackos-agent inventory
  rackos-agent metrics
  rackos-agent enroll --address HOST:PORT --ca FILE [--state-dir DIR]
  rackos-agent enroll --resume [--state-dir DIR]
  rackos-agent enroll-discard --confirm REQUEST_ID [--state-dir DIR]
  rackos-agent run [--state-dir DIR] [--address HOST:PORT] [--debug]

The inventory and metrics commands collect local system
information without requiring enrollment.

Enrollment tokens are read from standard input.

New enrollments require explicit administrator approval.
Enrollment state is securely persisted before submission.

If enrollment is interrupted, use enroll --resume.
Resuming uses the original stored appliance address,
trusted CA, request identity, and credentials.

The enroll-discard command removes local pending enrollment
state only after verifying that the appliance reports the
request as rejected or expired. Exact request ID confirmation
is required. Completed agent identities are never removed.

The run command requires completed enrollment state.

The optional run address overrides the stored appliance
address for the current execution without modifying
agent state.
`)
}
