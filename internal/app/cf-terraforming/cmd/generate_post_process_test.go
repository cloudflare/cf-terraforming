package cmd

import (
	"testing"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/stretchr/testify/assert"
	"github.com/zclconf/go-cty/cty"
)

func TestPostProcessMultipleResourceTypes(t *testing.T) {
	previousResourceType := resourceType
	t.Cleanup(func() { resourceType = previousResourceType })

	tests := []struct {
		resourceType      string
		otherResourceType string
		attribute         string
		value             cty.Value
		function          string
	}{
		{
			resourceType:      "cloudflare_stream_live_input",
			otherResourceType: "cloudflare_r2_bucket",
			attribute:         "meta",
			value:             cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal("example")}),
			function:          "jsonencode(",
		},
		{
			resourceType:      "cloudflare_observatory_scheduled_test",
			otherResourceType: "cloudflare_dns_record",
			attribute:         "url",
			value:             cty.StringVal("example.com/path"),
			function:          "urlencode(",
		},
	}

	for _, tt := range tests {
		t.Run(tt.resourceType, func(t *testing.T) {
			resourceType = tt.resourceType + "," + tt.otherResourceType
			f := hclwrite.NewEmptyFile()
			body := f.Body().AppendNewBlock("resource", []string{tt.resourceType, "example"}).Body()
			body.SetAttributeValue(tt.attribute, tt.value)

			postProcess(f, tt.resourceType)

			assert.Contains(t, string(body.GetAttribute(tt.attribute).Expr().BuildTokens(nil).Bytes()), tt.function)
		})
	}
}
