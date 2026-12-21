// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package imagevector

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	imagevectorutils "github.com/gardener/gardener/pkg/utils/imagevector"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Image vector", func() {
	BeforeEach(func() {
		GinkgoT().Setenv(imagevectorutils.OverrideEnv, "")
	})

	DescribeTable("resolves the mirrored Spegel index", func(architecture string) {
		image, err := ImageVector().FindImage("spegel", imagevectorutils.Architecture(architecture))
		Expect(err).NotTo(HaveOccurred())
		Expect(image.String()).To(MatchRegexp(`^europe-docker\.pkg\.dev/gardener-project/releases/3rd/spegel-org/spegel:v[0-9]+\.[0-9]+\.[0-9]+@sha256:[a-f0-9]{64}$`))
	},
		Entry("amd64", "amd64"),
		Entry("arm64", "arm64"),
	)

	DescribeTable("resolves the bootstrap image with the extension version as its default tag", func(architecture string) {
		vector, err := readImageVector()
		Expect(err).NotTo(HaveOccurred())
		image, err := vector.FindImage("spegel-peers", imagevectorutils.Architecture(architecture))
		Expect(err).NotTo(HaveOccurred())
		Expect(image.Ref).To(BeNil())
		Expect(image.Tag).To(BeNil())

		image.WithOptionalTag("v1.2.3")
		Expect(image.String()).To(Equal("europe-docker.pkg.dev/gardener-project/releases/gardener/extensions/registry-cache-spegel-peers:v1.2.3"))
	},
		Entry("amd64", "amd64"),
		Entry("arm64", "arm64"),
	)

	DescribeTable("accepts image references from IMAGEVECTOR_OVERWRITE", func(name string) {
		baseline, err := readImageVector()
		Expect(err).NotTo(HaveOccurred())
		registry, err := baseline.FindImage("registry")
		Expect(err).NotTo(HaveOccurred())

		ref := "registry.local.gardener.cloud:5001/" + name + ":dev@sha256:" + strings.Repeat("a", 64)
		setImageVectorOverride(fmt.Sprintf("images:\n- name: %s\n  ref: %s\n", name, ref))
		vector, err := readImageVector()
		Expect(err).NotTo(HaveOccurred())
		for _, architecture := range []string{"amd64", "arm64"} {
			image, err := vector.FindImage(name, imagevectorutils.Architecture(architecture))
			Expect(err).NotTo(HaveOccurred())
			image.WithOptionalTag("v1.2.3")
			Expect(image.String()).To(Equal(ref))
		}
		unchangedRegistry, err := vector.FindImage("registry")
		Expect(err).NotTo(HaveOccurred())
		Expect(unchangedRegistry.String()).To(Equal(registry.String()))
	},
		Entry("Spegel node image", "spegel"),
		Entry("local bootstrap image", "spegel-peers"),
	)

	DescribeTable("resolves bootstrap overrides with the extension version as a fallback", func(override, version, expected string) {
		setImageVectorOverride("images:\n- name: spegel-peers\n" + override)
		vector, err := readImageVector()
		Expect(err).NotTo(HaveOccurred())
		image, err := vector.FindImage("spegel-peers")
		Expect(err).NotTo(HaveOccurred())
		image.WithOptionalTag(version)
		Expect(image.String()).To(Equal(expected))
	},
		Entry("repository only", "  repository: registry.example/spegel-peers\n", "v1.2.3", "registry.example/spegel-peers:v1.2.3"),
		Entry("explicit tag", "  repository: registry.example/spegel-peers\n  tag: custom\n", "v1.2.3", "registry.example/spegel-peers:custom"),
		Entry("snapshot repository", "  repository: europe-docker.pkg.dev/gardener-project/snapshots/gardener/extensions/registry-cache-spegel-peers\n", "v1.2.3-abcdef", "europe-docker.pkg.dev/gardener-project/snapshots/gardener/extensions/registry-cache-spegel-peers:v1.2.3-abcdef"),
	)

	It("preserves the pinned digest when only the mirror repository is overridden", func() {
		baseline, err := readImageVector()
		Expect(err).NotTo(HaveOccurred())
		original, err := baseline.FindImage("spegel")
		Expect(err).NotTo(HaveOccurred())

		setImageVectorOverride("images:\n- name: spegel\n  repository: registry.example/spegel\n")
		vector, err := readImageVector()
		Expect(err).NotTo(HaveOccurred())
		image, err := vector.FindImage("spegel")
		Expect(err).NotTo(HaveOccurred())
		image.WithOptionalTag("v1.2.3")
		Expect(image.String()).To(Equal("registry.example/spegel:" + *original.Tag))
	})

	It("returns an error for an unreadable override file", func() {
		GinkgoT().Setenv(imagevectorutils.OverrideEnv, filepath.Join(GinkgoT().TempDir(), "missing.yaml"))
		_, err := readImageVector()
		Expect(err).To(HaveOccurred())
	})

	DescribeTable("rejects invalid overrides", func(contents string) {
		setImageVectorOverride(contents)
		_, err := readImageVector()
		Expect(err).To(HaveOccurred())
	},
		Entry("malformed YAML", "images: ["),
		Entry("missing image repository or reference", "images:\n- name: spegel\n"),
	)
})

func setImageVectorOverride(contents string) {
	GinkgoHelper()
	path := filepath.Join(GinkgoT().TempDir(), "images.yaml")
	Expect(os.WriteFile(path, []byte(contents), 0600)).To(Succeed())
	GinkgoT().Setenv(imagevectorutils.OverrideEnv, path)
}
