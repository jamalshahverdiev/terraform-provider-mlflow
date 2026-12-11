package provider

import (
	"context"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// httpURL accepts an http or https address with a host.
type httpURL struct{}

func (httpURL) Description(context.Context) string {
	return "must be an http or https URL with a host, without credentials, query or fragment"
}

func (v httpURL) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v httpURL) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	text := req.ConfigValue.ValueString()
	parsed, err := url.Parse(text)
	valid := err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" &&
		parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
	if !valid {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid tracking URI",
			"The value "+v.Description(ctx)+", for example https://mlflow.example.com. Credentials belong in "+
				"username and password.")
	}
}

// positiveDuration accepts what time.ParseDuration reads, above zero.
type positiveDuration struct{}

func (positiveDuration) Description(context.Context) string {
	return "must be a duration above zero, such as 30s or 2m"
}

func (v positiveDuration) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v positiveDuration) ValidateString(
	ctx context.Context, req validator.StringRequest, resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	duration, err := time.ParseDuration(req.ConfigValue.ValueString())
	if err != nil || duration <= 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid duration", "The value "+v.Description(ctx)+".")
	}
}
