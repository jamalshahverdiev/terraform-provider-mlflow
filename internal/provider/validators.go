package provider

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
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
// pass, SQLite stores them, and PostgreSQL refuses the 257th. The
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

// The limits of the model registry. MLflow validates none of the first two:
// they are what the columns of a database hold, which SQLite does not
// enforce and PostgreSQL does. The name is one character short of its
// column, because the basic-auth app writes it into a column of 255 as
// well, after the model was stored: a name of 256 characters is answered
// with an error there, for a model that then exists.
const (
	maxModelNameLength        = 255
	maxModelDescriptionLength = 5000
	maxAliasLength            = 255
)

// modelName accepts what MLflow accepts as the name of a registered model.
type modelName struct{}

func (modelName) Description(context.Context) string {
	return fmt.Sprintf("must have 1 to %d characters that are not all white space, without a slash (/) or a "+
		"colon (:), must not be \".\" nor start with \"..\", and must not be \"*\", which MLflow's basic-auth app "+
		"keeps for permissions on every model", maxModelNameLength)
}

func (v modelName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v modelName) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !validModelName(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid model name",
			fmt.Sprintf("The name %q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// validModelName applies the rules of the server, as real servers answered:
// a name that is empty once the white space around it is cut is refused as
// missing, a slash or a colon as invalid, and "." and whatever starts with
// ".." as a name that changes when it is read as a file path. The newest
// tested release refuses "*" under the basic-auth app; the older ones
// store it, where a permission on "*" means every model.
func validModelName(name string) bool {
	if length := utf8.RuneCountInString(name); length < 1 || length > maxModelNameLength {
		return false
	}
	if strings.IndexFunc(name, func(r rune) bool { return !pythonSpace(r) }) < 0 {
		return false
	}
	if strings.ContainsAny(name, "/:") {
		return false
	}
	return name != "." && !strings.HasPrefix(name, "..") && name != "*"
}

// pythonSpace reports what the server, which is written in Python, cuts
// from a name as white space: what Go calls a space, and the four
// separator characters of ASCII besides.
func pythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

var (
	// aliasCharacters is the character set MLflow allows in an alias:
	// letters and digits of any script, the underscore and the dash.
	aliasCharacters = regexp.MustCompile(`^[\p{L}\p{N}_\-]+$`)
	// versionAlias matches the aliases MLflow keeps for version numbers:
	// "v" and digits, also those of another script.
	versionAlias = regexp.MustCompile(`^[vV]\p{Nd}+$`)
)

// reservedAlias is the alias MLflow keeps for the newest version of a
// model, in any spelling of its case.
const reservedAlias = "latest"

// aliasName accepts what MLflow accepts as the alias of a registered model,
// so that an alias the server would refuse fails `terraform validate`.
type aliasName struct{}

func (aliasName) Description(context.Context) string {
	return fmt.Sprintf("must have 1 to %d characters, only letters, digits, underscores (_) and dashes (-), "+
		"must not be \"latest\" in any spelling of upper and lower case, and must not be \"v\" or \"V\" followed "+
		"only by digits: MLflow keeps those names for the newest version and for the version numbers",
		maxAliasLength)
}

func (v aliasName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v aliasName) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !validAlias(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid alias",
			fmt.Sprintf("The alias %q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

func validAlias(alias string) bool {
	if length := utf8.RuneCountInString(alias); length < 1 || length > maxAliasLength {
		return false
	}
	// Lower case as the server makes it, character by character, and not
	// by folding: a name that merely looks like the reserved one passes
	// there too.
	return aliasCharacters.MatchString(alias) && strings.ToLower(alias) != reservedAlias &&
		!versionAlias.MatchString(alias)
}

// notPromptTag refuses the tag keys under which MLflow keeps a prompt. A
// registered model that carries the first of them is a prompt to the
// server: it leaves the list of models and holds its name against them.
type notPromptTag struct{}

func (notPromptTag) Description(context.Context) string {
	return "must not start with \"" + client.PromptTagPrefix + "\": MLflow keeps its prompts in the model registry " +
		"and tells them from registered models by these tags, so setting one turns the model into a prompt"
}

func (v notPromptTag) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v notPromptTag) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if strings.HasPrefix(req.ConfigValue.ValueString(), client.PromptTagPrefix) {
		resp.Diagnostics.AddAttributeError(req.Path, "A tag of a prompt",
			fmt.Sprintf("The key %q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// The limits of a webhook. The server validates the length of the name. The
// others are what the columns of a database hold, which PostgreSQL enforces
// and SQLite does not. The secret is stored encrypted: 687 bytes are the
// most whose encrypted form fits the 1000 characters of its column, and a
// character outside ASCII takes more than one.
const (
	maxWebhookNameLength        = 63
	maxWebhookURLLength         = 500
	maxWebhookDescriptionLength = 1000
	maxWebhookSecretBytes       = 687
)

// webhookNamePattern is the rule of the server, which is narrower than its
// words: the letters are those of ASCII.
var webhookNamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)

// webhookName accepts what MLflow accepts as the name of a webhook.
type webhookName struct{}

func (webhookName) Description(context.Context) string {
	return fmt.Sprintf("must have 1 to %d characters, only the letters a to z and A to Z, digits, periods (.), "+
		"underscores (_) and dashes (-), and must start and end with a letter or a digit", maxWebhookNameLength)
}

func (v webhookName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v webhookName) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	name := req.ConfigValue.ValueString()
	if len(name) > maxWebhookNameLength || !webhookNamePattern.MatchString(name) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid webhook name",
			fmt.Sprintf("The name %q %s.", name, v.Description(ctx)))
	}
}

// notBlank refuses a text of nothing but white space, and looks at nothing
// else: the server stores the URL of a webhook byte for byte and decides
// itself which addresses it calls.
type notBlank struct{}

func (notBlank) Description(context.Context) string {
	return "must not be empty or only white space"
}

func (v notBlank) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v notBlank) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if strings.IndexFunc(req.ConfigValue.ValueString(), func(r rune) bool { return !pythonSpace(r) }) < 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Empty value", "The value "+v.Description(ctx)+".")
	}
}

// eventNamePattern is the spelling of the names in MLflow's API.
var eventNamePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// eventName accepts whatever is spelt like the entity or the action of an
// event. Which names and which pairs there are depends on the release of
// the server, so that is settled in the plan. The spelling does not: MLflow
// shows the names in lower case in places, and answers them with an error
// page when they are sent that way.
type eventName struct{}

func (eventName) Description(context.Context) string {
	return "must be in upper case, with underscores between words, such as MODEL_VERSION"
}

func (v eventName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v eventName) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !eventNamePattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid event",
			fmt.Sprintf("The name %q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// The limits of the objects of the AI Gateway. MLflow validates none of
// them: they are what the columns of a database hold, which PostgreSQL
// enforces and SQLite does not. A value of a secret has no limit there, and
// neither has auth_config. The keys of a secret have one together: see
// maskedValuesLength.
const (
	maxGatewayNameLength   = 255
	maxLLMProviderLength   = 64
	maxGatewayModelLength  = 256
	maxMaskedValuesLength  = 500
	shortestMaskedValue    = 8
	maskedValueShownBefore = 3
	maskedValueShownAfter  = 4
)

// maskedValuesLength is the number of characters MLflow needs to keep the
// keys of a secret. It stores them with the masked form of each value, as
// one JSON text written by Python, in a column of 500 characters: braces
// around it, each key and each mask in quotes with a colon and a space
// between them, and a comma and a space between the entries.
func maskedValuesLength(value map[string]string) int {
	length := len("{}")
	for key, element := range value {
		length += pythonJSONLength(key) + len(": ") + pythonJSONLength(maskOf(element))
	}
	if len(value) > 1 {
		length += len(", ") * (len(value) - 1)
	}
	return length
}

// maskOf is what MLflow shows of a value of a secret, which for a value of
// eight characters is seven of them. Only its length matters here: the mask
// itself goes nowhere.
func maskOf(value string) string {
	characters := []rune(value)
	if len(characters) < shortestMaskedValue {
		return "***"
	}
	return string(characters[:maskedValueShownBefore]) + "..." + string(characters[len(characters)-maskedValueShownAfter:])
}

// pythonJSONLength is the length of a text as Python's json module writes
// it, the quotes included. It escapes everything outside printable ASCII:
// the quote, the backslash and the five control characters with a short
// form take two characters, every other one six, and a character beyond the
// Basic Multilingual Plane twelve, as two halves.
func pythonJSONLength(text string) int {
	length := len(`""`)
	for _, r := range text {
		switch {
		case strings.ContainsRune("\"\\\n\r\t\b\f", r):
			length += 2
		case r >= ' ' && r <= '~':
			length++
		case r > 0xFFFF:
			length += 12
		default:
			length += 6
		}
	}
	return length
}

// secretValue holds the value of a gateway secret to the one limit its keys
// have. A value Terraform does not know yet has a mask of a length nobody
// can tell, and the server is left to judge.
type secretValue struct{}

func (secretValue) Description(context.Context) string {
	return fmt.Sprintf("must have keys that MLflow can keep: it stores them, each with the masked form of its "+
		"value, as one JSON text of at most %d characters, which is what a server on PostgreSQL takes",
		maxMaskedValuesLength)
}

func (v secretValue) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v secretValue) ValidateMap(ctx context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	value := map[string]string{}
	for key, element := range req.ConfigValue.Elements() {
		text, ok := element.(types.String)
		if !ok || text.IsNull() || text.IsUnknown() {
			return
		}
		value[key] = text.ValueString()
	}
	if needed := maskedValuesLength(value); needed > maxMaskedValuesLength {
		// The number, and nothing of the values it was counted from.
		resp.Diagnostics.AddAttributeError(req.Path, "The keys of the secret are too long",
			fmt.Sprintf("The value %s. The keys of this one need %d.", v.Description(ctx), needed))
	}
}

// apiBase is the one key of auth_config that MLflow reads itself.
const apiBase = "api_base"

// authConfig refuses the api_base that the server would not keep as it is
// written. From the release that checks the address on, MLflow cuts the
// white space around it and takes an empty one for none: the state could
// never agree with such a configuration. What address it accepts is the
// server's to say.
type authConfig struct{}

func (authConfig) Description(context.Context) string {
	return "must not have an " + apiBase + " that is empty or has white space around it: MLflow stores the address " +
		"without that white space, and an empty one not at all"
}

func (v authConfig) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v authConfig) ValidateMap(ctx context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	address, ok := req.ConfigValue.Elements()[apiBase].(types.String)
	if !ok || address.IsNull() || address.IsUnknown() {
		return
	}
	text := address.ValueString()
	if text == "" || strings.TrimFunc(text, pythonSpace) != text {
		resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(apiBase), "Invalid "+apiBase,
			"The value "+v.Description(ctx)+".")
	}
}

// maxEndpointNameLength is the longest name a server on PostgreSQL stores
// for an endpoint. MLflow itself sets no limit.
const maxEndpointNameLength = 255

// endpointNamePattern is MLflow's own rule for the name of an endpoint. The
// letters are those of ASCII, and unlike the name of a webhook it may start
// and end with any of the signs.
var endpointNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// endpointName accepts what MLflow and a database with columns of a fixed
// width accept as the name of an endpoint. The name is a part of the
// address that applications call the endpoint at.
type endpointName struct{}

func (endpointName) Description(context.Context) string {
	return fmt.Sprintf("must have 1 to %d characters, only the letters a to z and A to Z, digits, periods (.), "+
		"underscores (_) and dashes (-)", maxEndpointNameLength)
}

func (v endpointName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v endpointName) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	name := req.ConfigValue.ValueString()
	if len(name) > maxEndpointNameLength || !endpointNamePattern.MatchString(name) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid endpoint name",
			fmt.Sprintf("The name %q %s.", name, v.Description(ctx)))
	}
}

// experimentIDPattern is the id of an experiment as a server with a database
// gives it out: a number, without a sign and without leading zeros.
var experimentIDPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// experimentNumber accepts the id of an experiment as a server gives it out
// whose store is a database, the one kind of server that has the AI
// Gateway. MLflow reads the experiment of an endpoint as a number. The two
// older tested releases answer anything else with the status of a fault of
// the server, and a number that is written another way, such as "007", is
// stored as the number: the state would not be what the plan said.
type experimentNumber struct{}

func (experimentNumber) Description(context.Context) string {
	return "must be the id of an experiment as the server gives it out: a number, in digits only and without " +
		"leading zeros"
}

func (v experimentNumber) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v experimentNumber) ValidateString(
	ctx context.Context, req validator.StringRequest, resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if id := req.ConfigValue.ValueString(); !experimentIDPattern.MatchString(id) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid experiment id",
			fmt.Sprintf("The value %q %s.", id, v.Description(ctx)))
	}
}

// choiceName accepts whatever is spelt like one of the names MLflow gives
// the values of a setting that is a choice. Which names there are depends
// on the release of the server, so that is settled in the plan. The
// spelling does not: every release answers a name in lower case as one it
// does not know.
type choiceName struct {
	// example is one valid name, for the sentence of the error.
	example string
}

func (v choiceName) Description(context.Context) string {
	return "must be in upper case, with underscores between words, such as " + v.example
}

func (v choiceName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v choiceName) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !eventNamePattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
			fmt.Sprintf("The value %q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}

// The rules of the name of a workspace, as the newest tested release has
// them. The two older ones also refuse two hyphens in a row, which the
// plan says from the capability table: see refusedWorkspaceName.
const (
	minWorkspaceNameLength = 2
	maxWorkspaceNameLength = 63
)

var workspaceNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// reservedWorkspaceNames are the names the server keeps for the first part
// of its own paths.
var reservedWorkspaceNames = []string{"workspaces", "api", "ajax-api", "static-files"}

// workspaceName accepts what MLflow accepts as the name of a workspace.
// The name of the default workspace is among it: nothing creates that
// workspace, and a resource that imported it names it.
type workspaceName struct{}

func (workspaceName) Description(context.Context) string {
	return fmt.Sprintf("must have %d to %d characters, only the letters a to z in lower case, digits and dashes (-), "+
		"must start and end with a letter or a digit, and must not be one of the names the server keeps for itself: %s",
		minWorkspaceNameLength, maxWorkspaceNameLength, strings.Join(reservedWorkspaceNames, ", "))
}

func (v workspaceName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v workspaceName) ValidateString(
	ctx context.Context, req validator.StringRequest, resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if name := req.ConfigValue.ValueString(); !validWorkspaceName(name) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid workspace name",
			fmt.Sprintf("The name %q %s.", name, v.Description(ctx)))
	}
}

func validWorkspaceName(name string) bool {
	return len(name) >= minWorkspaceNameLength && len(name) <= maxWorkspaceNameLength &&
		workspaceNamePattern.MatchString(name) && !slices.Contains(reservedWorkspaceNames, name)
}

// artifactRoot accepts what the newest tested release takes as the default
// artifact root of a workspace and stores as it is sent: a URI with a
// scheme, or an absolute path, without white space around it and without a
// fragment. The server cuts such white space, so the state could never
// agree with the configuration, and every tested release refuses a
// fragment. A path that is not absolute is stored by the older tested
// releases, and the clients of the server then write their artifacts
// relative to their own working directory.
//
// What a setting of the server decides is left to the server, whose
// sentence is passed on: the length of the root, and the schemes it takes.
type artifactRoot struct{}

func (artifactRoot) Description(context.Context) string {
	return "must be a URI with a scheme, such as s3://bucket/prefix, or an absolute path, without white space " +
		"before or after it and without a fragment, which is a # with something after it"
}

func (v artifactRoot) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v artifactRoot) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if root := req.ConfigValue.ValueString(); !validArtifactRoot(root) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid artifact root",
			fmt.Sprintf("The value %q %s. Leave the attribute out for a workspace that uses the artifact root of the "+
				"server.", root, v.Description(ctx)))
	}
}

// validArtifactRoot reports whether the newest tested release stores a
// root as it is given. A scheme of one letter is none to MLflow: it reads
// "C:team-a" as a path.
func validArtifactRoot(root string) bool {
	if root == "" || strings.TrimFunc(root, pythonSpace) != root {
		return false
	}
	// A # at the very end is no fragment to MLflow, which stores the root
	// with it.
	if _, fragment, found := strings.Cut(root, "#"); found && fragment != "" {
		return false
	}
	scheme := uriScheme.FindStringSubmatch(root)
	return (scheme != nil && len(scheme[1]) > 1) || strings.HasPrefix(root, "/")
}

// The limits of a role, as the newest tested release has them. The two
// older ones leave them to the database: PostgreSQL holds both to the same
// numbers there, with an error in its own words, and SQLite stores more.
const (
	maxRoleNameLength        = 255
	maxRoleDescriptionLength = 1024
)

// roleName accepts the names the server takes for a role that somebody
// creates. The newest tested release refuses the rest in words of its own.
// The two older ones leave the length and the NUL character to the
// database, and every tested release keeps the prefix of the roles in which
// it holds the permissions of single users.
type roleName struct{}

func (roleName) Description(context.Context) string {
	return fmt.Sprintf("must have 1 to %d characters, not only white space, no NUL character, and must not start "+
		"with %s, which the server keeps for roles of its own", maxRoleNameLength, client.DirectPermissionsPrefix)
}

func (v roleName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v roleName) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if reason := invalidRoleName(req.ConfigValue.ValueString()); reason != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid role name",
			fmt.Sprintf("The name %s. A name %s.", reason, v.Description(ctx)))
	}
}

// invalidRoleName says what is wrong with a name for a role, in words that
// follow "a name that" or "the name", and nothing when the name is one the
// server takes. The length is counted in characters, as the server counts.
func invalidRoleName(name string) string {
	length := utf8.RuneCountInString(name)
	switch {
	case length < 1 || length > maxRoleNameLength:
		return fmt.Sprintf("has %d characters", length)
	case strings.IndexFunc(name, func(r rune) bool { return !pythonSpace(r) }) < 0:
		return "is only white space"
	case !withoutNUL.MatchString(name):
		return "has a NUL character in it"
	case strings.HasPrefix(name, client.DirectPermissionsPrefix):
		return "starts with " + client.DirectPermissionsPrefix
	default:
		return ""
	}
}

// lowerCaseNamePattern is how MLflow spells the types of the objects a
// permission of a role is for.
var lowerCaseNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// lowerCaseName accepts whatever is spelt like one of those types. Which
// types there are depends on the release of the server, so that is settled
// in the plan. The spelling does not: every release answers a type in upper
// case as one it does not know.
type lowerCaseName struct {
	// example is one valid name, for the sentence of the error.
	example string
}

func (v lowerCaseName) Description(context.Context) string {
	return "must be in lower case, with underscores between words, such as " + v.example
}

func (v lowerCaseName) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v lowerCaseName) ValidateString(
	ctx context.Context, req validator.StringRequest, resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !lowerCaseNamePattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
			fmt.Sprintf("The value %q %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}
