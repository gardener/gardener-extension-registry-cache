// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"

	"github.com/go-logr/logr"
	"github.com/spf13/cobra"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	certutil "k8s.io/client-go/util/cert"
	"k8s.io/component-base/version"
	"k8s.io/component-base/version/verflag"
)

// NewBootstrapCommand creates the command serving Spegel bootstrap peers.
func NewBootstrapCommand(log logr.Logger) *cobra.Command {
	options := NewOptions()
	log = log.WithName("spegel-bootstrap")
	cmd := &cobra.Command{
		Use:           "spegel-bootstrap",
		Short:         "Serve Shoot node addresses for Spegel peer discovery.",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			verflag.PrintAndExitIfRequested()
			if err := options.Validate(); err != nil {
				return err
			}
			cmd.SilenceUsage = true
			log.Info("Starting Spegel bootstrap server", "version", version.Get())
			return options.run(cmd.Context(), log)
		},
	}
	verflag.AddFlags(cmd.Flags())
	options.AddFlags(cmd.Flags())
	return cmd
}

func (o *Options) run(ctx context.Context, log logr.Logger) error {
	client, err := o.newShootClient()
	if err != nil {
		return err
	}
	server, err := newServer(o, client, log)
	if err != nil {
		return err
	}
	return server.run(ctx)
}

func (o *Options) newShootClient() (nodeLister, error) {
	// Validate the CA bundle: client-go accepts an empty CA
	// file, which would leave the server running without usable Shoot access.
	if _, err := certutil.NewPool(o.ShootCAFile); err != nil {
		return nil, fmt.Errorf("validate Shoot API CA bundle: %w", err)
	}
	client, err := typedcorev1.NewForConfig(&rest.Config{
		Host:            o.ShootAPIServer,
		BearerTokenFile: o.ShootTokenFile,
		TLSClientConfig: rest.TLSClientConfig{CAFile: o.ShootCAFile},
		Timeout:         nodeListTimeout,
		UserAgent:       "gardener-extension-spegel-bootstrap",
	})
	if err != nil {
		return nil, fmt.Errorf("create Shoot API client: %w", err)
	}
	return client.Nodes(), nil
}
