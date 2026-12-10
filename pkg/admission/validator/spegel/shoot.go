// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package spegel

import (
	"context"
	"fmt"

	extensionswebhook "github.com/gardener/gardener/extensions/pkg/webhook"
	gardencore "github.com/gardener/gardener/pkg/apis/core"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener-extension-registry-cache/pkg/admission/validator/helper"
	spegelapi "github.com/gardener/gardener-extension-registry-cache/pkg/apis/spegel"
	"github.com/gardener/gardener-extension-registry-cache/pkg/apis/spegel/validation"
	"github.com/gardener/gardener-extension-registry-cache/pkg/constants"
)

type shoot struct {
	decoder runtime.Decoder
}

// NewShootValidator returns a Shoot validator for the registry-spegel extension configuration and its updates.
func NewShootValidator(decoder runtime.Decoder) extensionswebhook.Validator {
	return &shoot{decoder: decoder}
}

// Validate validates the registry-spegel configuration in the given Shoot object.
func (s *shoot) Validate(_ context.Context, newObj, _ client.Object) error {
	shoot, ok := newObj.(*gardencore.Shoot)
	if !ok {
		return fmt.Errorf("wrong object type %T", newObj)
	}

	i, ext := helper.FindExtension(shoot.Spec.Extensions, constants.RegistrySpegelExtensionType)
	if i == -1 || (ext.Disabled != nil && *ext.Disabled) {
		return nil
	}

	for _, worker := range shoot.Spec.Provider.Workers {
		if worker.CRI == nil || worker.CRI.Name != "containerd" {
			return fmt.Errorf("container runtime needs to be containerd when the %s extension is enabled", constants.RegistrySpegelExtensionType)
		}
	}

	providerConfigPath := field.NewPath("spec", "extensions").Index(i).Child("providerConfig")
	if ext.ProviderConfig == nil {
		return field.Required(providerConfigPath, fmt.Sprintf("providerConfig is required for the %s extension", constants.RegistrySpegelExtensionType))
	}

	spegelConfig := &spegelapi.SpegelConfig{}
	if err := runtime.DecodeInto(s.decoder, ext.ProviderConfig.Raw, spegelConfig); err != nil {
		return fmt.Errorf("failed to decode providerConfig: %w", err)
	}

	return validation.ValidateSpegelConfig(spegelConfig, providerConfigPath).ToAggregate()
}
