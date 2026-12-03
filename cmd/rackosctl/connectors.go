package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/tschleining/rackos/internal/appliance/config"
	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/database"
)

const connectorCommandTimeout = 10 * time.Second

func runConnectors(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
) error {
	if len(args) == 0 ||
		args[0] == "help" ||
		args[0] == "--help" ||
		args[0] == "-h" {
		printConnectorUsage(stdout)
		return nil
	}

	if args[0] != "init-key" {
		return errors.New(
			"unknown connectors command; run rackosctl connectors help",
		)
	}

	defaultDir := config.Default().DataDir

	if value, ok := os.LookupEnv(
		"RACKOS_DATA_DIR",
	); ok {
		defaultDir = value
	}

	flags := flag.NewFlagSet(
		"connectors init-key",
		flag.ContinueOnError,
	)

	// Do not echo arbitrary malformed arguments.
	flags.SetOutput(io.Discard)

	dataDir := flags.String(
		"data-dir",
		defaultDir,
		"RackOS appliance data directory",
	)

	confirmOffline := flags.Bool(
		"confirm-offline",
		false,
		"confirm the appliance is stopped",
	)

	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printConnectorUsage(stdout)
			return nil
		}

		return errors.New(
			"invalid connectors arguments; run rackosctl connectors help",
		)
	}

	if flags.NArg() != 0 {
		return errors.New(
			"unexpected positional arguments",
		)
	}

	if strings.TrimSpace(*dataDir) == "" {
		return errors.New(
			"data directory cannot be empty",
		)
	}

	if !*confirmOffline {
		return errors.New(
			"stop the appliance and provide --confirm-offline",
		)
	}

	ctx, cancel := context.WithTimeout(
		ctx,
		connectorCommandTimeout,
	)
	defer cancel()

	// Do not create or migrate an appliance
	// database through this command.
	db, err := database.OpenExisting(
		ctx,
		*dataDir,
	)
	if err != nil {
		return err
	}
	defer db.Close()

	repository := connectors.NewCredentialKeyRepository(db)

	if err := repository.Initialize(ctx); err != nil {
		return err
	}

	_, err = fmt.Fprintln(
		stdout,
		"Connector credential encryption key initialized",
	)

	return err
}

func printConnectorUsage(w io.Writer) {
	fmt.Fprint(w, `RackOS connector administration

Usage:
  rackosctl connectors init-key
    --confirm-offline
    [--data-dir DIR]

  rackosctl connectors help

Commands:
  init-key  Initialize connector credential encryption.

Stop the appliance before initializing connector
credential encryption.

The default data directory is ./data, or the value
of RACKOS_DATA_DIR when configured.

This command requires an existing appliance database
with the current schema version.

Use this command only for a fresh connector credential
subsystem on a known authoritative appliance database.

Existing, missing, mismatched, or partially initialized
credential keys are not automatically replaced.

This command is not a key recovery or rotation operation.
`)
}
