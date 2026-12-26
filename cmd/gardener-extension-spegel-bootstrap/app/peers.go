// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const nodeListTimeout = 10 * time.Second

type nodeLister interface {
	List(context.Context, metav1.ListOptions) (*corev1.NodeList, error)
}

// peerAddrInfo uses the libp2p peer.AddrInfo JSON contract without depending on
// libp2p. Nodes do not expose Spegel peer IDs, so ID is empty; Spegel discovers
// the actual peer ID during connection establishment. Address-only multiaddrs
// let Spegel supply the transport and its configured router port.
type peerAddrInfo struct {
	ID    string   `json:"ID"`
	Addrs []string `json:"Addrs"`
}

type peerHandler struct {
	nodes nodeLister
	limit int
	log   logr.Logger
}

func (h *peerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// client-go applies its REST timeout after waiting for the rate limiter.
	// Bound the entire operation to leave time to write the HTTP response.
	ctx, cancel := context.WithTimeout(r.Context(), nodeListTimeout)
	defer cancel()
	nodes, err := h.nodes.List(ctx, metav1.ListOptions{})
	if err != nil {
		h.log.Error(err, "Failed to list Shoot nodes")
		http.Error(w, "failed to list Shoot nodes", http.StatusInternalServerError)
		return
	}
	peers := peersForNodes(nodes.Items, h.limit)
	if len(peers) == 0 {
		h.log.Error(errors.New("no usable internal node addresses"), "Failed to find bootstrap peers")
		http.Error(w, "no usable internal node addresses", http.StatusInternalServerError)
		return
	}
	data, err := json.Marshal(peers)
	if err != nil {
		h.log.Error(err, "Failed to encode bootstrap peers")
		http.Error(w, "failed to encode bootstrap peers", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(data); err != nil {
		h.log.Error(err, "Failed to write bootstrap peers")
	}
}

func peersForNodes(nodes []corev1.Node, limit int) []peerAddrInfo {
	nodes = slices.Clone(nodes)
	slices.SortFunc(nodes, func(a, b corev1.Node) int {
		if priority := cmp.Compare(nodePriority(a), nodePriority(b)); priority != 0 {
			return priority
		}
		return strings.Compare(a.Name, b.Name)
	})
	peers := make([]peerAddrInfo, 0, min(len(nodes), limit))
	for _, node := range nodes {
		var ips []netip.Addr
		for _, address := range node.Status.Addresses {
			if address.Type != corev1.NodeInternalIP {
				continue
			}
			ip, err := netip.ParseAddr(address.Address)
			if err != nil {
				continue
			}
			ip = ip.Unmap()
			if ip.Zone() != "" || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
				continue
			}
			ips = append(ips, ip)
		}
		slices.SortFunc(ips, netip.Addr.Compare)
		ips = slices.Compact(ips)
		if len(ips) == 0 {
			continue
		}
		peer := peerAddrInfo{Addrs: make([]string, 0, len(ips))}
		for _, ip := range ips {
			protocol := "/ip6/"
			if ip.Is4() {
				protocol = "/ip4/"
			}
			peer.Addrs = append(peer.Addrs, protocol+ip.String())
		}
		peers = append(peers, peer)
		if len(peers) == limit {
			break
		}
	}
	return peers
}

func nodePriority(node corev1.Node) int {
	if node.DeletionTimestamp != nil {
		return 2
	}
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue {
			return 0
		}
	}
	// Spegel starts before kubelet, so retain nodes that are not Ready as
	// fallback candidates for initial cluster bootstrap.
	return 1
}
