// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"testing"
	"testing/synctest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestSpegelBootstrap(t *testing.T) {
	RegisterFailHandler(Fail)
	// synctest requires a concrete *testing.T, which GinkgoT does not provide.
	// Register the timing specs here so each can run in its own time bubble.
	describePeerTimingSpecs(func(spec func(context.Context)) {
		synctest.Test(t, func(t *testing.T) {
			defer GinkgoRecover()
			spec(t.Context())
		})
	})
	RunSpecs(t, "Spegel Bootstrap Suite")
}
