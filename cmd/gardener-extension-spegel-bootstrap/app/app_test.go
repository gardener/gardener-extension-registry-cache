// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = Describe("Shoot API client", func() {
	var options *Options

	BeforeEach(func() {
		api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/nodes" || r.Header.Get("Authorization") != "Bearer shoot-token" {
				http.Error(w, "unexpected path or credentials", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"apiVersion":"v1","kind":"NodeList","items":[{"metadata":{"name":"shoot-node"}}]}`)
		}))
		DeferCleanup(api.Close)

		options = NewOptions()
		options.ShootAPIServer = api.URL
		options.ShootCAFile = writeBootstrapTestFile("ca.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw}))
		options.ShootTokenFile = writeBootstrapTestFile("token", []byte("shoot-token"))
	})

	It("uses the configured CA and token to list Shoot nodes", func(ctx SpecContext) {
		client, err := options.newShootClient()
		Expect(err).NotTo(HaveOccurred())
		nodes, err := client.List(ctx, metav1.ListOptions{})
		Expect(err).NotTo(HaveOccurred())
		Expect(nodes.Items).To(HaveLen(1))
		Expect(nodes.Items[0].Name).To(Equal("shoot-node"))
	})

	DescribeTable("rejects invalid credentials", func(change func(*Options)) {
		change(options)
		_, err := options.newShootClient()
		Expect(err).To(HaveOccurred())
	},
		Entry("missing CA bundle", func(o *Options) { o.ShootCAFile = filepath.Join(GinkgoT().TempDir(), "missing") }),
		Entry("empty CA bundle", func(o *Options) { o.ShootCAFile = writeBootstrapTestFile("ca.crt", nil) }),
		Entry("malformed CA bundle", func(o *Options) { o.ShootCAFile = writeBootstrapTestFile("ca.crt", []byte("invalid")) }),
		Entry("missing token", func(o *Options) { o.ShootTokenFile = filepath.Join(GinkgoT().TempDir(), "missing") }),
		Entry("empty token", func(o *Options) { o.ShootTokenFile = writeBootstrapTestFile("token", nil) }),
	)
})

func writeBootstrapTestFile(name string, data []byte) string {
	GinkgoHelper()
	path := filepath.Join(GinkgoT().TempDir(), name)
	Expect(os.WriteFile(path, data, 0600)).To(Succeed())
	return path
}
