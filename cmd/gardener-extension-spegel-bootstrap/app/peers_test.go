// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
)

var _ = Describe("Peer handler", func() {
	DescribeTable("response contract", func(nodes []corev1.Node, listErr error, status int, body string) {
		handler := &peerHandler{
			nodes: nodeListerFunc(func(context.Context, metav1.ListOptions) (*corev1.NodeList, error) {
				return &corev1.NodeList{Items: nodes}, listErr
			}),
			limit: 3,
			log:   logr.Discard(),
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/bootstrap-nodes", nil))
		Expect(response.Code).To(Equal(status))
		if status == http.StatusOK {
			Expect(response.Body.String()).To(MatchJSON(body))
			Expect(response.Header().Get("Content-Type")).To(Equal("application/json"))
		} else {
			Expect(response.Body.String()).To(Equal(body))
		}
	},
		Entry("IPv4 AddrInfo with an empty peer ID",
			[]corev1.Node{nodeForBootstrapTest("node", "", false, "10.0.0.1")}, nil,
			http.StatusOK, `[{"ID":"","Addrs":["/ip4/10.0.0.1"]}]`),
		Entry("IPv6 AddrInfo with an empty peer ID",
			[]corev1.Node{nodeForBootstrapTest("node", "", false, "fd00::1")}, nil,
			http.StatusOK, `[{"ID":"","Addrs":["/ip6/fd00::1"]}]`),
		Entry("API error", nil, errors.New("API unavailable"), http.StatusInternalServerError, "failed to list Shoot nodes\n"),
		Entry("empty node list", nil, nil, http.StatusInternalServerError, "no usable internal node addresses\n"),
		Entry("no usable internal addresses",
			[]corev1.Node{nodeForBootstrapTest("node", "", false, "invalid")}, nil,
			http.StatusInternalServerError, "no usable internal node addresses\n"),
	)
})

var _ = Describe("Peer selection", func() {
	DescribeTable("prefers healthy nodes", func(nodes []corev1.Node, limit int, expected []peerAddrInfo) {
		Expect(peersForNodes(nodes, limit)).To(Equal(expected))
	},
		Entry("unavailable nodes do not displace healthy peers",
			[]corev1.Node{
				nodeForBootstrapTest("a-not-ready", corev1.ConditionFalse, false, "10.0.0.1"),
				nodeForBootstrapTest("b-unknown", corev1.ConditionUnknown, false, "10.0.0.2"),
				nodeForBootstrapTest("c-terminating", corev1.ConditionTrue, true, "10.0.0.3"),
				nodeForBootstrapTest("z-ready", corev1.ConditionTrue, false, "10.0.0.6"),
				nodeForBootstrapTest("y-ready", corev1.ConditionTrue, false, "10.0.0.5"),
				nodeForBootstrapTest("x-ready", corev1.ConditionTrue, false, "fd00::4", "10.0.0.4"),
			}, 3,
			[]peerAddrInfo{
				{Addrs: []string{"/ip4/10.0.0.4", "/ip6/fd00::4"}},
				{Addrs: []string{"/ip4/10.0.0.5"}},
				{Addrs: []string{"/ip4/10.0.0.6"}},
			}),
		Entry("fallback fills remaining slots before terminating nodes",
			[]corev1.Node{
				nodeForBootstrapTest("a-terminating", corev1.ConditionTrue, true, "10.0.0.1"),
				nodeForBootstrapTest("b-not-ready", corev1.ConditionFalse, false, "10.0.0.2"),
				nodeForBootstrapTest("c-ready", corev1.ConditionTrue, false, "10.0.0.3"),
			}, 2,
			[]peerAddrInfo{{Addrs: []string{"/ip4/10.0.0.3"}}, {Addrs: []string{"/ip4/10.0.0.2"}}}),
		Entry("initial bootstrap works without Ready nodes",
			[]corev1.Node{
				nodeForBootstrapTest("c-unknown", corev1.ConditionUnknown, false, "10.0.0.3"),
				nodeForBootstrapTest("b-not-ready", corev1.ConditionFalse, false, "10.0.0.2"),
				nodeForBootstrapTest("a-no-condition", "", false, "10.0.0.1"),
			}, 2,
			[]peerAddrInfo{{Addrs: []string{"/ip4/10.0.0.1"}}, {Addrs: []string{"/ip4/10.0.0.2"}}}),
		Entry("Ready nodes without usable addresses do not prevent fallback",
			[]corev1.Node{
				nodeForBootstrapTest("a-ready", corev1.ConditionTrue, false, "invalid"),
				nodeForBootstrapTest("b-not-ready", corev1.ConditionFalse, false, "fd00::2"),
			}, 1,
			[]peerAddrInfo{{Addrs: []string{"/ip6/fd00::2"}}}),
	)

	It("normalizes and deduplicates usable internal addresses", func() {
		node := nodeForBootstrapTest("node", corev1.ConditionTrue, false,
			"fd00:0:0:0:0:0:0:2", "fd00::1", "fd00::2",
			"10.0.0.2", "::ffff:10.0.0.1", "10.0.0.1", "10.0.0.2",
			"invalid", "", "0.0.0.0", "::", "::ffff:0.0.0.0",
			"127.0.0.1", "::1", "169.254.1.1", "fe80::1", "fe80::1%eth0", "224.0.0.1", "ff02::1",
		)
		node.Status.Addresses = append(node.Status.Addresses,
			corev1.NodeAddress{Type: corev1.NodeExternalIP, Address: "192.0.2.1"},
			corev1.NodeAddress{Type: corev1.NodeHostName, Address: "node.example"},
		)
		Expect(peersForNodes([]corev1.Node{node}, 1)).To(Equal([]peerAddrInfo{
			{Addrs: []string{"/ip4/10.0.0.1", "/ip4/10.0.0.2", "/ip6/fd00::1", "/ip6/fd00::2"}},
		}))
	})

	DescribeTable("limits nodes while preserving both address families and deterministic selection", func(limit int, expected []peerAddrInfo) {
		nodes := []corev1.Node{
			nodeForBootstrapTest("b-node", corev1.ConditionTrue, false, "10.0.0.2"),
			nodeForBootstrapTest("a-node", corev1.ConditionTrue, false, "fd00::1", "10.0.0.1"),
		}
		original := (&corev1.NodeList{Items: nodes}).DeepCopy().Items
		Expect(peersForNodes(nodes, limit)).To(Equal(expected))
		reversed := slices.Clone(nodes)
		slices.Reverse(reversed)
		Expect(peersForNodes(reversed, limit)).To(Equal(expected))
		Expect(nodes).To(Equal(original), "peer selection must not mutate the node list")
	},
		Entry("one node", 1, []peerAddrInfo{{Addrs: []string{"/ip4/10.0.0.1", "/ip6/fd00::1"}}}),
		Entry("exact node count", 2, []peerAddrInfo{{Addrs: []string{"/ip4/10.0.0.1", "/ip6/fd00::1"}}, {Addrs: []string{"/ip4/10.0.0.2"}}}),
		Entry("more than node count", 5, []peerAddrInfo{{Addrs: []string{"/ip4/10.0.0.1", "/ip6/fd00::1"}}, {Addrs: []string{"/ip4/10.0.0.2"}}}),
	)
})

func describePeerTimingSpecs(withFakeTime func(func(context.Context))) {
	Describe("Peer request timing", func() {
		DescribeTable("bounds slow node listing", func(timeout time.Duration) {
			withFakeTime(func(ctx context.Context) {
				if timeout < 10*time.Second {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, timeout)
					defer cancel()
				}
				handler := &peerHandler{
					nodes: nodeListerFunc(func(ctx context.Context, _ metav1.ListOptions) (*corev1.NodeList, error) {
						<-ctx.Done()
						return nil, ctx.Err()
					}),
					limit: 3,
					log:   logr.Discard(),
				}
				response := httptest.NewRecorder()
				start := time.Now()
				handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, "/bootstrap-nodes", nil))
				Expect(response.Code).To(Equal(http.StatusInternalServerError))
				Expect(time.Since(start)).To(Equal(timeout))
			})
		},
			Entry("with the list deadline", 10*time.Second),
			Entry("with an earlier request deadline", 2*time.Second),
		)

		It("includes client-side throttling in the list deadline", func() {
			withFakeTime(func(ctx context.Context) {
				// Use a real client-go client with its default rate limiter and an instant
				// API response. Virtual time reproduces concurrent bootstrap requests
				// without network I/O or waiting ten real seconds for the deadline.
				client, err := typedcorev1.NewForConfig(&rest.Config{
					Host:    "https://shoot.example",
					Timeout: 10 * time.Second,
					Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body: io.NopCloser(strings.NewReader(`{"apiVersion":"v1","kind":"NodeList","items":[{
								"metadata":{"name":"node"},"status":{"addresses":[{"type":"InternalIP","address":"10.0.0.1"}]}
							}]}`)),
						}, nil
					}),
				})
				Expect(err).NotTo(HaveOccurred())
				handler := &peerHandler{nodes: client.Nodes(), limit: 3, log: logr.Discard()}
				results := make(chan int, 100)
				start := time.Now()
				for range cap(results) {
					go func() {
						response := httptest.NewRecorder()
						handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, "/bootstrap-nodes", nil))
						results <- response.Code
					}()
				}
				var succeeded, failed int
				for range cap(results) {
					status := <-results
					Expect(status).To(BeElementOf(http.StatusOK, http.StatusInternalServerError))
					if status == http.StatusOK {
						succeeded++
					} else {
						failed++
					}
				}
				Expect(time.Since(start)).To(BeNumerically("<=", 10*time.Second))
				Expect(succeeded).To(BeNumerically(">", 0))
				Expect(failed).To(BeNumerically(">", 0))
			})
		})

		It("honors request cancellation immediately", func() {
			withFakeTime(func(ctx context.Context) {
				ctx, cancel := context.WithCancel(ctx)
				defer cancel()
				started := make(chan struct{})
				go func() {
					<-started
					cancel()
				}()
				handler := &peerHandler{
					nodes: nodeListerFunc(func(ctx context.Context, _ metav1.ListOptions) (*corev1.NodeList, error) {
						close(started)
						<-ctx.Done()
						return nil, ctx.Err()
					}),
					limit: 3,
					log:   logr.Discard(),
				}
				response := httptest.NewRecorder()
				start := time.Now()
				handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, "/bootstrap-nodes", nil))
				Expect(response.Code).To(Equal(http.StatusInternalServerError))
				Expect(time.Since(start)).To(BeZero())
			})
		})
	})
}

func nodeForBootstrapTest(name string, ready corev1.ConditionStatus, terminating bool, addresses ...string) corev1.Node {
	node := corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if terminating {
		now := metav1.Now()
		node.DeletionTimestamp = &now
	}
	if ready != "" {
		node.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: ready}}
	}
	for _, address := range addresses {
		node.Status.Addresses = append(node.Status.Addresses, corev1.NodeAddress{Type: corev1.NodeInternalIP, Address: address})
	}
	return node
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type nodeListerFunc func(context.Context, metav1.ListOptions) (*corev1.NodeList, error)

func (f nodeListerFunc) List(ctx context.Context, options metav1.ListOptions) (*corev1.NodeList, error) {
	return f(ctx, options)
}
