package harnesses

import (
	"encoding/json"

	"github.com/ryanhelms/harness-router/internal/spi"
)

const PiCatalogProviderID = "harness-router-pi"

// PiCatalogDescriptor builds the declarative static harness-catalog@1 descriptor
// contributing Pi Coding Agent metadata without upstream harness-detection PRs.
func PiCatalogDescriptor(pluginVersion string) (spi.ProviderDescriptor, error) {
	if pluginVersion == "" {
		pluginVersion = "0.2.0"
	}
	adapter := "pi"
	payload := spi.HarnessCatalogListResult{
		Definitions: []spi.HarnessCatalogDefinition{
			{
				ID:             "pi",
				Name:           "Pi Coding Agent",
				Vendor:         "Pi",
				Binaries:       []string{"pi"},
				ProjectMarkers: []string{".pi"},
				GlobalPaths: &spi.HarnessCatalogGlobalPaths{
					ConfigDir:     "~/.pi",
					ModelsFile:    "~/.pi/agent/models.json",
					ExtensionsDir: "~/.pi/agent/extensions",
				},
				Capabilities: &spi.HarnessCatalogCapabilities{
					MCP:            true,
					Hooks:          true,
					Skills:         true,
					Plugins:        true,
					Symlinks:       true,
					AgentsMdNative: true,
				},
				Adapter: &adapter,
				Metadata: &spi.HarnessCatalogMetadata{
					ContributedBy: "ryanhelms/harness-router",
					ConfigRootEnv: "PI_CODING_AGENT_DIR",
					Protocol:      "chat",
				},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return spi.ProviderDescriptor{}, err
	}
	enabled := true
	return spi.ProviderDescriptor{
		SPIVersion:      spi.Version,
		Contract:        spi.ContractHarnessCatalog,
		ContractVersion: "1.0.0",
		ID:              PiCatalogProviderID,
		Name:            "Harness Router Pi Catalog Contributor",
		Version:         pluginVersion,
		Enabled:         &enabled,
		Priority:        100,
		Stage:           "default",
		Features:        []string{"list-definitions"},
		Transport:       spi.TransportStatic,
		Static: map[string]json.RawMessage{
			"list-definitions": raw,
		},
		Metadata: &spi.ProviderMetadata{
			RegisteredBy: "ryanhelms/harness-router@" + pluginVersion,
		},
	}, nil
}

// RegisterPiCatalog writes the static harness-catalog@1 descriptor unless
// HARNESS_ROUTER_HOME is isolated without HARNESS_SPI_HOME.
func RegisterPiCatalog(pluginVersion string, opts spi.RegisterOptions) (spi.RegisterResult, error) {
	desc, err := PiCatalogDescriptor(pluginVersion)
	if err != nil {
		return spi.RegisterResult{}, err
	}
	return spi.RegisterProvider(desc, opts)
}
