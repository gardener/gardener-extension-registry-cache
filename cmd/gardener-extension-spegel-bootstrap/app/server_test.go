// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = Describe("Server", func() {
	var fixture *serverTLSFixture

	BeforeEach(func() {
		fixture = newServerTLSFixture()
	})

	DescribeTable("requires a trusted client certificate", func(ctx SpecContext, certificate string, version uint16, allowed bool) {
		var calls atomic.Int32
		running := startBootstrapTestServer(ctx, fixture.options, nodeListerFunc(func(context.Context, metav1.ListOptions) (*corev1.NodeList, error) {
			calls.Add(1)
			return &corev1.NodeList{Items: []corev1.Node{nodeForBootstrapTest("node", corev1.ConditionTrue, false, "10.0.0.1")}}, nil
		}))
		cert := map[string]*tls.Certificate{
			"trusted": &fixture.trusted, "untrusted": &fixture.untrusted, "expired": &fixture.expired,
		}[certificate]
		config := fixture.clientConfig(cert)
		config.MinVersion = version
		config.MaxVersion = version
		client := newBootstrapTestHTTPClient(config)
		response, err := client.Get(running.peersURL + "/bootstrap-nodes")
		if response != nil {
			defer response.Body.Close()
		}
		if allowed {
			Expect(err).NotTo(HaveOccurred())
			Expect(response.StatusCode).To(Equal(http.StatusOK))
			Expect(calls.Load()).To(Equal(int32(1)))
		} else {
			Expect(err).To(HaveOccurred(), "the TLS handshake must reject the client")
			Expect(calls.Load()).To(BeZero(), "rejected clients must not reach peer discovery")
		}
	},
		Entry("trusted TLS 1.2 client", "trusted", uint16(tls.VersionTLS12), true),
		Entry("trusted TLS 1.3 client", "trusted", uint16(tls.VersionTLS13), true),
		Entry("missing certificate", "", uint16(tls.VersionTLS13), false),
		Entry("untrusted certificate", "untrusted", uint16(tls.VersionTLS13), false),
		Entry("expired certificate", "expired", uint16(tls.VersionTLS13), false),
	)

	It("keeps plaintext health checks independent of peer discovery and isolates the endpoints", func(ctx SpecContext) {
		var calls atomic.Int32
		running := startBootstrapTestServer(ctx, fixture.options, nodeListerFunc(func(context.Context, metav1.ListOptions) (*corev1.NodeList, error) {
			calls.Add(1)
			return nil, errors.New("Shoot API unavailable")
		}))
		healthClient := newBootstrapTestHTTPClient(nil)
		peersClient := newBootstrapTestHTTPClient(fixture.clientConfig(&fixture.trusted))
		Expect(checkBootstrapResponse(ctx, healthClient, http.MethodGet, running.healthURL+"/health", http.StatusOK)).To(MatchJSON("{\"status\":\"ok\"}"))
		checkBootstrapResponse(ctx, healthClient, http.MethodGet, running.healthURL+"/bootstrap-nodes", http.StatusNotFound)
		checkBootstrapResponse(ctx, healthClient, http.MethodPost, running.healthURL+"/health", http.StatusMethodNotAllowed)
		checkBootstrapResponse(ctx, peersClient, http.MethodGet, running.peersURL+"/health", http.StatusNotFound)
		checkBootstrapResponse(ctx, peersClient, http.MethodPost, running.peersURL+"/bootstrap-nodes", http.StatusMethodNotAllowed)
		Expect(calls.Load()).To(BeZero(), "health or rejected requests must not query the Shoot API")
		checkBootstrapResponse(ctx, peersClient, http.MethodGet, running.peersURL+"/bootstrap-nodes", http.StatusInternalServerError)
		checkBootstrapResponse(ctx, healthClient, http.MethodGet, running.healthURL+"/health", http.StatusOK)
		Expect(calls.Load()).To(Equal(int32(1)))
	})

	It("cancels in-flight requests and closes both listeners on shutdown", func(ctx SpecContext) {
		started := make(chan struct{})
		running := startBootstrapTestServer(ctx, fixture.options, nodeListerFunc(func(ctx context.Context, _ metav1.ListOptions) (*corev1.NodeList, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}))
		client := newBootstrapTestHTTPClient(fixture.clientConfig(&fixture.trusted))
		type result struct {
			status int
			err    error
		}
		results := make(chan result, 1)
		go func() {
			response, err := client.Get(running.peersURL + "/bootstrap-nodes")
			if err != nil {
				results <- result{err: err}
				return
			}
			defer response.Body.Close()
			_, err = io.Copy(io.Discard, response.Body)
			results <- result{status: response.StatusCode, err: err}
		}()
		Eventually(started, 5*time.Second).Should(BeClosed(), "peer discovery did not start")
		running.cancel()
		Expect(running.wait()).To(Succeed())
		var response result
		Eventually(results, 5*time.Second).Should(Receive(&response), "in-flight request did not finish")
		Expect(response.err).NotTo(HaveOccurred())
		Expect(response.status).To(Equal(http.StatusInternalServerError))
		running.checkListenersClosed()
	})

	It("propagates a serving failure and stops both listeners", func(ctx SpecContext) {
		running := startBootstrapTestServer(ctx, fixture.options, nil)
		client := newBootstrapTestHTTPClient(nil)
		checkBootstrapResponse(ctx, client, http.MethodGet, running.healthURL+"/health", http.StatusOK)
		Expect(running.health.Close()).To(Succeed())
		err := running.wait()
		Expect(err).To(MatchError(net.ErrClosed))
		Expect(err.Error()).To(ContainSubstring("serve health checks"))
		running.checkListenersClosed()
	})

	DescribeTable("reports bind failures", func(ctx SpecContext, endpoint, expected string) {
		occupied := newBootstrapTestListener()
		if endpoint == "peers" {
			fixture.options.PeersBindAddress = occupied.Addr().String()
		} else {
			fixture.options.HealthBindAddress = occupied.Addr().String()
		}
		srv, err := newServer(fixture.options, nil, logr.Discard())
		Expect(err).NotTo(HaveOccurred())
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		Expect(srv.run(runCtx)).To(MatchError(ContainSubstring(expected)))
	},
		Entry("peers listener", "peers", "listen for bootstrap peers"),
		Entry("health listener", "health", "listen for health checks"),
	)

	DescribeTable("rejects invalid TLS files", func(change func(*Options)) {
		change(fixture.options)
		_, err := newServer(fixture.options, nil, logr.Discard())
		Expect(err).To(HaveOccurred())
	},
		Entry("missing server certificate", func(o *Options) { o.TLSCertFile = filepath.Join(GinkgoT().TempDir(), "missing") }),
		Entry("invalid server key", func(o *Options) { o.TLSKeyFile = writeBootstrapTestFile("key", []byte("invalid")) }),
		Entry("missing client CA", func(o *Options) { o.ClientCAFile = filepath.Join(GinkgoT().TempDir(), "missing") }),
		Entry("empty client CA", func(o *Options) { o.ClientCAFile = writeBootstrapTestFile("ca", nil) }),
		Entry("invalid client CA", func(o *Options) { o.ClientCAFile = writeBootstrapTestFile("ca", []byte("invalid")) }),
	)
})

type runningBootstrapTestServer struct {
	peers, health       net.Listener
	peersURL, healthURL string
	cancel              context.CancelFunc
	done                chan struct{}
	err                 error
}

func startBootstrapTestServer(ctx context.Context, options *Options, nodes nodeLister) *runningBootstrapTestServer {
	GinkgoHelper()
	srv, err := newServer(options, nodes, logr.Discard())
	Expect(err).NotTo(HaveOccurred())
	peers, health := newBootstrapTestListener(), newBootstrapTestListener()
	ctx, cancel := context.WithCancel(ctx)
	running := &runningBootstrapTestServer{
		peers: peers, health: health,
		peersURL: "https://" + peers.Addr().String(), healthURL: "http://" + health.Addr().String(),
		cancel: cancel, done: make(chan struct{}),
	}
	go func() {
		running.err = srv.serve(ctx, peers, health)
		close(running.done)
	}()
	DeferCleanup(func() {
		cancel()
		defer srv.peers.Close()
		defer srv.health.Close()
		Eventually(running.done, 5*time.Second).Should(BeClosed(), "server did not finish during cleanup")
	})
	return running
}

func (s *runningBootstrapTestServer) wait() error {
	GinkgoHelper()
	Eventually(s.done, 5*time.Second).Should(BeClosed(), "server did not stop")
	return s.err
}

func (s *runningBootstrapTestServer) checkListenersClosed() {
	GinkgoHelper()
	for _, listener := range []net.Listener{s.peers, s.health} {
		connection, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
		if connection != nil {
			connection.Close()
		}
		Expect(err).To(HaveOccurred(), "listener at %s is still accepting connections", listener.Addr())
	}
}

func newBootstrapTestListener() net.Listener {
	GinkgoHelper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { listener.Close() })
	return listener
}

func newBootstrapTestHTTPClient(config *tls.Config) *http.Client {
	GinkgoHelper()
	transport := &http.Transport{TLSClientConfig: config}
	DeferCleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

func checkBootstrapResponse(ctx context.Context, client *http.Client, method, url string, status int) string {
	GinkgoHelper()
	request, err := http.NewRequestWithContext(ctx, method, url, nil)
	Expect(err).NotTo(HaveOccurred())
	response, err := client.Do(request)
	Expect(err).NotTo(HaveOccurred())
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(status), "%s %s: body %q", method, url, body)
	return string(body)
}

type serverTLSFixture struct {
	options                     *Options
	roots                       *x509.CertPool
	trusted, untrusted, expired tls.Certificate
}

func newServerTLSFixture() *serverTLSFixture {
	GinkgoHelper()
	ca := newBootstrapTestCertificate(nil, x509.Certificate{
		Subject: pkix.Name{CommonName: "trusted CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	})
	server := newBootstrapTestCertificate(ca, x509.Certificate{
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
	})
	trusted := newBootstrapTestCertificate(ca, x509.Certificate{ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, KeyUsage: x509.KeyUsageDigitalSignature})
	untrustedCA := newBootstrapTestCertificate(nil, x509.Certificate{
		Subject: pkix.Name{CommonName: "untrusted CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	})
	untrusted := newBootstrapTestCertificate(untrustedCA, x509.Certificate{ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, KeyUsage: x509.KeyUsageDigitalSignature})
	expired := newBootstrapTestCertificate(ca, x509.Certificate{
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
		NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: time.Now().Add(-time.Hour),
	})
	options := NewOptions()
	options.PeersBindAddress, options.HealthBindAddress = "127.0.0.1:0", "127.0.0.1:0"
	options.TLSCertFile = writeBootstrapTestFile("server.crt", server.certPEM)
	options.TLSKeyFile = writeBootstrapTestFile("server.key", server.keyPEM)
	options.ClientCAFile = writeBootstrapTestFile("ca.crt", ca.certPEM)
	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	return &serverTLSFixture{options: options, roots: roots, trusted: trusted.tls, untrusted: untrusted.tls, expired: expired.tls}
}

func (f *serverTLSFixture) clientConfig(cert *tls.Certificate) *tls.Config {
	config := &tls.Config{RootCAs: f.roots, MinVersion: tls.VersionTLS12}
	if cert != nil {
		// Send the supplied certificate even when its CA is not advertised by the
		// server, so the untrusted-certificate test exercises server verification.
		config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return cert, nil }
	}
	return config
}

type bootstrapTestCertificate struct {
	cert            *x509.Certificate
	key             ed25519.PrivateKey
	certPEM, keyPEM []byte
	tls             tls.Certificate
}

func newBootstrapTestCertificate(parent *bootstrapTestCertificate, template x509.Certificate) *bootstrapTestCertificate {
	GinkgoHelper()
	publicKey, key, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	template.SerialNumber, err = rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	Expect(err).NotTo(HaveOccurred())
	if template.NotBefore.IsZero() {
		template.NotBefore = time.Now().Add(-time.Hour)
	}
	if template.NotAfter.IsZero() {
		template.NotAfter = time.Now().Add(time.Hour)
	}
	issuer, signingKey := &template, key
	if parent != nil {
		issuer, signingKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, issuer, publicKey, signingKey)
	Expect(err).NotTo(HaveOccurred())
	cert, err := x509.ParseCertificate(der)
	Expect(err).NotTo(HaveOccurred())
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	Expect(err).NotTo(HaveOccurred())
	return &bootstrapTestCertificate{
		cert: cert, key: key,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		tls:     tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert},
	}
}
