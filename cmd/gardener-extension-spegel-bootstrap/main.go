// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"

	"github.com/gardener/gardener/pkg/logger"
	"sigs.k8s.io/controller-runtime/pkg/manager/signals"

	"github.com/gardener/gardener-extension-registry-cache/cmd/gardener-extension-spegel-bootstrap/app"
)

func main() {
	log := logger.MustNewZapLogger(logger.InfoLevel, logger.FormatJSON)
	if err := app.NewBootstrapCommand(log).ExecuteContext(signals.SetupSignalHandler()); err != nil {
		log.Error(err, "Error executing the Spegel bootstrap command")
		os.Exit(1)
	}
}
