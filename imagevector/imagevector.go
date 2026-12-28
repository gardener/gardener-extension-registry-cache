// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package imagevector

import (
	_ "embed"

	"github.com/gardener/gardener/pkg/utils/imagevector"
	"k8s.io/apimachinery/pkg/util/runtime"
)

var (
	//go:embed images.yaml
	imagesYAML  string
	imageVector imagevector.ImageVector
)

func init() {
	var err error

	imageVector, err = readImageVector()
	runtime.Must(err)
}

func readImageVector() (imagevector.ImageVector, error) {
	vector, _, err := imagevector.Read([]byte(imagesYAML))
	if err != nil {
		return nil, err
	}

	vector, _, err = imagevector.WithEnvOverride(vector, nil, imagevector.OverrideEnv)
	return vector, err
}

// ImageVector is the image vector that contains all the needed images.
func ImageVector() imagevector.ImageVector {
	return imageVector
}
