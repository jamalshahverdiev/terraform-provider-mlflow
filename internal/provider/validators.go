package provider

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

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

// The limits MLflow puts on an experiment and its tags. The name is what
// the database column holds: MLflow's own validation lets 500 characters
// pass, SQLite stores them, and PostgreSQL and MySQL refuse the 257th. The
// value of a tag is what the oldest supported release takes; from MLflow
// 3.16.0 the server would take 20000.
const (
	maxExperimentNameLength = 256
	maxTagKeyLength         = 250
	maxTagValueLength       = 5000
)

// tagKeyCharacters is the character set MLflow allows in the key of a tag:
// letters and digits of any script, and "_-. :/".
var tagKeyCharacters = regexp.MustCompile(`^[\p{L}\p{N}_\-. :/]+$`)

// tagKey accepts what MLflow accepts as the key of a tag, so that a key the
// server would refuse fails `terraform validate` and not an apply that has
// already written the other tags.
type tagKey struct{}

func (tagKey) Description(context.Context) string {
	return fmt.Sprintf("must have 1 to %d characters, only letters, digits, underscores (_), dashes (-), "+
		"periods (.), spaces, colons (:) and slashes (/), and must read as a file path that is already in "+
		"its shortest form: no leading or trailing slash, no doubled slash, no \".\" or \"..\" segment",
		maxTagKeyLength)
}

func (v tagKey) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v tagKey) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !validTagKey(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid tag key",
			fmt.Sprintf("The key %q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// validTagKey applies the three rules of the server. The last one is its
// guard against names that change when they are used as a file path: the
// key has to be what cleaning it as a path gives, and must not leave the
// directory it would be in.
func validTagKey(key string) bool {
	if length := utf8.RuneCountInString(key); length < 1 || length > maxTagKeyLength {
		return false
	}
	if !tagKeyCharacters.MatchString(key) {
		return false
	}
	return path.Clean(key) == key && key != "." && !strings.HasPrefix(key, "..") && !strings.HasPrefix(key, "/")
}

// uriScheme matches the scheme a URI starts with.
var uriScheme = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.\-]*):`)

// artifactLocation accepts the locations MLflow stores as they are sent. A
// relative path it resolves against the working directory of the server
// process, so that "relative/path" comes back as "/relative/path" from one
// server and as "/home/mlflow/relative/path" from another: the state could
// never agree with such a configuration.
type artifactLocation struct{}

func (artifactLocation) Description(context.Context) string {
	return "must be a URI with a scheme, such as s3://bucket/prefix, or an absolute path; a relative path, " +
		"also after file:, is resolved by the server against its own working directory and stored as " +
		"something else, and so is a location whose scheme is file in any other spelling than lower case"
}

func (v artifactLocation) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v artifactLocation) ValidateString(
	ctx context.Context, req validator.StringRequest, resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !storedAsSent(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid artifact location",
			fmt.Sprintf("The value %q %s. Leave the attribute out to let the server choose.",
				req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// fileScheme is the one scheme under which MLflow looks at the path.
const fileScheme = "file"

// storedAsSent reports whether MLflow keeps an artifact location unchanged.
func storedAsSent(location string) bool {
	rest := location
	if scheme := uriScheme.FindStringSubmatch(location); scheme != nil {
		switch {
		case scheme[1] == fileScheme:
			rest = location[len(scheme[0]):]
		case strings.EqualFold(scheme[1], fileScheme):
			// MLflow does not take "FILE:" for the scheme it knows, but for
			// the start of a relative path, and stores "file:///FILE:/...".
			return false
		default:
			return true
		}
	}
	return strings.HasPrefix(rest, "/")
}
