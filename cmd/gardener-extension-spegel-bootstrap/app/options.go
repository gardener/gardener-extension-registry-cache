// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	kubeapiserverconstants "github.com/gardener/gardener/pkg/component/kubernetes/apiserver/constants"
	"github.com/spf13/pflag"
)

// Options holds the bootstrap server and Shoot API connection configuration.
type Options struct {
	PeersBindAddress  string
	HealthBindAddress string
	Limit             int
	TLSCertFile       string
	TLSKeyFile        string
	ClientCAFile      string
	ShootAPIServer    string
	ShootTokenFile    string
	ShootCAFile       string
}

// NewOptions returns the default bootstrap configuration.
func NewOptions() *Options {
	return &Options{
		PeersBindAddress:  ":443",
		HealthBindAddress: ":8080",
		Limit:             3,
		TLSCertFile:       "/var/run/secrets/certs/tls.crt",
		TLSKeyFile:        "/var/run/secrets/certs/tls.key",
		ClientCAFile:      "/var/run/secrets/certs/bundle.crt",
		ShootAPIServer:    "https://" + net.JoinHostPort(v1beta1constants.DeploymentNameKubeAPIServer, strconv.Itoa(kubeapiserverconstants.Port)),
		ShootTokenFile:    "/var/run/secrets/cluster-access/token",
		ShootCAFile:       "/var/run/secrets/cluster-access/bundle.crt",
	}
}

// AddFlags adds the bootstrap configuration to the command flags.
func (o *Options) AddFlags(fs *pflag.FlagSet) {
	fs.StringVar(&o.PeersBindAddress, "peers-bind-address", o.PeersBindAddress, "Address for the mTLS peer discovery listener.")
	fs.StringVar(&o.HealthBindAddress, "health-bind-address", o.HealthBindAddress, "Address for the plaintext health listener.")
	fs.IntVar(&o.Limit, "limit", o.Limit, "Maximum number of bootstrap nodes; all internal addresses of each selected node are returned.")
	fs.StringVar(&o.TLSCertFile, "tls-cert-file", o.TLSCertFile, "Path to the server TLS certificate.")
	fs.StringVar(&o.TLSKeyFile, "tls-key-file", o.TLSKeyFile, "Path to the server TLS private key.")
	fs.StringVar(&o.ClientCAFile, "client-ca-file", o.ClientCAFile, "Path to the CA bundle for verifying client certificates.")
	fs.StringVar(&o.ShootAPIServer, "shoot-api-server", o.ShootAPIServer, "HTTPS URL of the Shoot Kubernetes API server.")
	fs.StringVar(&o.ShootTokenFile, "shoot-token-file", o.ShootTokenFile, "Path to the rotating Shoot API bearer token.")
	fs.StringVar(&o.ShootCAFile, "shoot-ca-file", o.ShootCAFile, "Path to the CA bundle for verifying the Shoot API server.")
}

// Validate checks the configuration before clients and listeners are created.
func (o *Options) Validate() error {
	var errs []error
	for _, listener := range []struct {
		name    string
		address string
	}{
		{"peers-bind-address", o.PeersBindAddress},
		{"health-bind-address", o.HealthBindAddress},
	} {
		_, port, err := net.SplitHostPort(listener.address)
		if err != nil {
			errs = append(errs, fmt.Errorf("invalid %s: %w", listener.name, err))
			continue
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			errs = append(errs, fmt.Errorf("%s must have a port between 1 and 65535", listener.name))
		}
	}
	if o.PeersBindAddress == o.HealthBindAddress {
		errs = append(errs, errors.New("peer and health listeners must use different addresses"))
	}
	if o.Limit < 1 {
		errs = append(errs, errors.New("limit must be positive"))
	}
	apiURL, err := url.Parse(o.ShootAPIServer)
	if err != nil || apiURL.Scheme != "https" || apiURL.Host == "" || apiURL.User != nil || apiURL.RawQuery != "" || apiURL.Fragment != "" {
		errs = append(errs, errors.New("shoot-api-server must be an HTTPS URL without credentials, query, or fragment"))
	}
	for _, file := range []struct {
		name string
		path string
	}{
		{"tls-cert-file", o.TLSCertFile},
		{"tls-key-file", o.TLSKeyFile},
		{"client-ca-file", o.ClientCAFile},
		{"shoot-token-file", o.ShootTokenFile},
		{"shoot-ca-file", o.ShootCAFile},
	} {
		if file.path == "" {
			errs = append(errs, fmt.Errorf("%s must not be empty", file.name))
		}
	}
	return errors.Join(errs...)
}
