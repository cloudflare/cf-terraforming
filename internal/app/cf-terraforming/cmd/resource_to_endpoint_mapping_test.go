package cmd

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-exec/tfexec"
	"github.com/spf13/viper"
)

// TestResourceGenerationV5MappedResourcesInProviderSchema checks that every
// resource type in resourceToEndpoint exists in the installed v5 provider.
// generate stops with "failed to find ... in the initialized provider schema"
// for a mapped type the provider has removed, as soon as the API returns one.
func TestResourceGenerationV5MappedResourcesInProviderSchema(t *testing.T) {
	workingDir := viper.GetString("terraform-install-path")
	execPath, err := findOrInstallTerraform()
	if err != nil {
		t.Fatalf("could not find or install Terraform: %v", err)
	}

	tf, err := tfexec.NewTerraform(workingDir, execPath)
	if err != nil {
		t.Fatal(err)
	}

	_, providerVersions, err := tf.Version(context.Background(), true)
	if err != nil {
		t.Fatalf("failed to read the Terraform and provider versions: %v", err)
	}

	registryPath := ""
	for provider := range providerVersions {
		if strings.Contains(provider, "/cloudflare/cloudflare") {
			registryPath = provider
		}
	}
	if registryPath == "" {
		t.Fatalf("no cloudflare provider initialized in %s", workingDir)
	}
	if v := providerVersions[registryPath].String(); !strings.HasPrefix(v, "5") {
		t.Skipf("provider %s is initialized, the mapping is only used with v5", v)
	}

	ps, err := tf.ProvidersSchema(context.Background())
	if err != nil {
		t.Fatalf("failed to read the provider schema: %v", err)
	}
	schema := ps.Schemas[registryPath]
	if schema == nil {
		t.Fatalf("no schema for %s", registryPath)
	}

	var missing []string
	for resourceType := range resourceToEndpoint {
		if _, ok := schema.ResourceSchemas[resourceType]; !ok {
			missing = append(missing, resourceType)
		}
	}
	sort.Strings(missing)

	if len(missing) > 0 {
		t.Errorf("resourceToEndpoint maps resource types that provider %s doesn't have: %s", providerVersions[registryPath], strings.Join(missing, ", "))
	}
}
