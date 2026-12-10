// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	extensionscmdwebhook "github.com/gardener/gardener/extensions/pkg/webhook/cmd"

	cachevalidator "github.com/gardener/gardener-extension-registry-cache/pkg/admission/validator/cache"
	mirrorvalidator "github.com/gardener/gardener-extension-registry-cache/pkg/admission/validator/mirror"
	spegelvalidator "github.com/gardener/gardener-extension-registry-cache/pkg/admission/validator/spegel"
)

// GardenWebhookSwitchOptions are the extensionscmdwebhook.SwitchOptions for the admission webhooks.
func GardenWebhookSwitchOptions() *extensionscmdwebhook.SwitchOptions {
	return extensionscmdwebhook.NewSwitchOptions(
		extensionscmdwebhook.Switch(cachevalidator.Name, cachevalidator.New),
		extensionscmdwebhook.Switch(mirrorvalidator.Name, mirrorvalidator.New),
		extensionscmdwebhook.Switch(spegelvalidator.Name, spegelvalidator.New),
	)
}
