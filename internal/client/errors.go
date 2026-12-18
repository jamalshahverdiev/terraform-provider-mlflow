package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// MLflow's error codes the provider tells apart. The HTTP status is no
// guide to them: RESOURCE_ALREADY_EXISTS arrives as 400, and INVALID_STATE
// and FEATURE_DISABLED as 500.
const (
	codeNotFound               = "RESOURCE_DOES_NOT_EXIST"
	codeAlreadyExists          = "RESOURCE_ALREADY_EXISTS"
	codeInvalidState           = "INVALID_STATE"
	codeBadRequest             = "BAD_REQUEST"
	codeInvalidParameter       = "INVALID_PARAMETER_VALUE"
	codePermissionDenied       = "PERMISSION_DENIED"
	codeFeatureDisabled        = "FEATURE_DISABLED"
	codeTemporarilyUnavailable = "TEMPORARILY_UNAVAILABLE"
	codeInternalError          = "INTERNAL_ERROR"
	codeNotImplemented         = "NOT_IMPLEMENTED"
)

// APIError is an answer of the server that is not a success.
type APIError struct {
	Method string
	Path   string
	Status int
	// Code is MLflow's error_code. It is empty when the body was not an
	// MLflow error: plain text from the auth app, or an HTML page from the
	// web framework or from a proxy.
	Code string
	// Message is MLflow's message, or the readable start of another body.
	Message string
	// Location is where a redirect that was not followed points to.
	Location string
	// MissingWorkspace is set when the answer is not about the object the
	// call asked for: the request went to this workspace and the server
	// does not have it. See IsWorkspaceMissing.
	MissingWorkspace string
	// reads says that the request changed nothing although it was no GET.
	reads bool
}

// isWrite reports whether the request may have changed something.
func (e *APIError) isWrite() bool {
	return e.Method != http.MethodGet && !e.reads
}

func (e *APIError) Error() string {
	prefix := fmt.Sprintf("%s %s: HTTP %d", e.Method, e.Path, e.Status)
	var text string
	switch {
	case e.Code != "":
		text = fmt.Sprintf("%s %s: %s", prefix, e.Code, e.Message)
	case e.isRedirect():
		text = fmt.Sprintf("%s, a redirect to %s that was not followed", prefix, e.Location)
	case e.Message == "":
		text = prefix + " with an empty body"
	default:
		text = fmt.Sprintf("%s, and the body is not an MLflow error: %s", prefix, e.Message)
	}
	switch {
	case e.MissingWorkspace != "":
		text += fmt.Sprintf("; the request was sent to the workspace %q, which the server does not have, "+
			"so this says nothing about the object itself", e.MissingWorkspace)
	case e.isRedirect() && e.isWrite():
		text += "; the provider does not send a write on to another address: if the server has moved, " +
			"for example from http to https, set tracking_uri to the new address"
	case e.mayBeApplied():
		text += appliedAllTheSame
	}
	return text
}

// appliedAllTheSame ends the error of a write whose fate is not known. The
// provider does not send such a write twice on its own, because the first
// one may have arrived.
const appliedAllTheSame = "; the server may have applied the request all the same"

func (e *APIError) isRedirect() bool {
	return e.Status >= 300 && e.Status < 400
}

// mayBeApplied reports an answer to a write that does not say whether the
// write happened: a proxy lost MLflow's answer (502, 504), or MLflow or the
// proxy was unavailable at some point of handling it (503).
func (e *APIError) mayBeApplied() bool {
	if !e.isWrite() || e.workspacesOff() {
		return false
	}
	switch e.Status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// namesMissingWorkspace reports whether the answer is MLflow's refusal of
// the workspace a request was sent to. The server resolves the workspace
// before it looks at the call, and answers every call to a workspace it
// does not have with this message and the code of an object not found.
func (e *APIError) namesMissingWorkspace(workspace string) bool {
	return e.Code == codeNotFound && e.Message == fmt.Sprintf("Workspace '%s' not found", workspace)
}

// workspacesOff reports the answer of a route about workspaces on a server
// that runs without them: a 503 in plain text, sent before the route does
// anything. Unlike the other 503s it is final, and it says for certain that
// nothing was applied.
func (e *APIError) workspacesOff() bool {
	return e.Status == http.StatusServiceUnavailable && e.Code == "" &&
		strings.Contains(e.Message, "disabled because the server is running without workspaces support")
}

// hostRefused reports the answer of MLflow's host check, which runs before
// authentication on everything but the health and the version routes: a
// 403 in plain text for a request whose Host header is not on the server's
// list.
func (e *APIError) hostRefused() bool {
	return e.Status == http.StatusForbidden && e.Code == "" && strings.HasPrefix(e.Message, "Invalid Host header")
}

// newAPIError reads the body as MLflow's {"error_code", "message"}. A body
// of any other shape keeps an empty Code, which is a class of its own.
func newAPIError(method, path string, answer *response) *APIError {
	apiErr := &APIError{
		Method:   method,
		Path:     path,
		Status:   answer.status,
		Location: answer.header.Get("Location"),
	}
	var body struct {
		Code    string `json:"error_code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(answer.body, &body); err == nil && body.Code != "" {
		apiErr.Code = body.Code
		apiErr.Message = withoutStatement(body.Message)
		return apiErr
	}
	apiErr.Message = readable(answer.body)
	return apiErr
}

// withoutStatement cuts a message where SQLAlchemy starts to print the
// failed statement and its parameters. MLflow passes that dump on, and for
// a duplicate user the parameters are the password hash.
func withoutStatement(message string) string {
	before, _, _ := strings.Cut(message, "\n[SQL:")
	return strings.TrimSpace(before)
}

const maxMessageLength = 300

var (
	htmlTitle  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	whitespace = regexp.MustCompile(`\s+`)
)

// readable turns a body that is not an MLflow error into one line for an
// error message: the title of an HTML page, or the start of the text.
func readable(body []byte) string {
	if isHTML(body) {
		if title := htmlTitle.FindSubmatch(body); title != nil {
			return fmt.Sprintf("an HTML page titled %q", oneLine(string(title[1])))
		}
		return "an HTML page"
	}
	return oneLine(string(body))
}

func oneLine(text string) string {
	line := strings.TrimSpace(whitespace.ReplaceAllString(text, " "))
	if len(line) > maxMessageLength {
		return line[:maxMessageLength] + "..."
	}
	return line
}

// isHTML sniffs the body. The Content-Type header cannot tell: MLflow
// labels its own plain-text answers, the version among them, as text/html.
func isHTML(body []byte) bool {
	return strings.HasPrefix(strings.TrimSpace(string(body[:min(len(body), 512)])), "<")
}

func hasCode(err error, code string) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.Code == code
}

// IsNotFound reports that the server says the object does not exist. A 404
// without MLflow's error code is not this: see IsRouteMissing. Neither is
// the answer to a request that went to a workspace the server does not
// have: see IsWorkspaceMissing.
func IsNotFound(err error) bool {
	return hasCode(err, codeNotFound) && !IsWorkspaceMissing(err)
}

// IsWorkspaceMissing reports that the request was sent to a workspace the
// server does not have: one that is misspelt, was deleted, or belongs to
// another server. MLflow answers that with the code of an object that does
// not exist, for every call. It must never be read as "the object is gone":
// with a wrong workspace every object would read as gone at once.
//
// The class is about the workspace of the request, the one InWorkspace or
// the configuration selected. Calls about workspaces themselves are sent
// without one.
func IsWorkspaceMissing(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.MissingWorkspace != ""
}

// IsAlreadyExists reports that an object of that name already exists.
func IsAlreadyExists(err error) bool {
	return hasCode(err, codeAlreadyExists)
}

// IsInvalidState reports that the server refuses the change in the object's
// present state, for example a delete of something still in use. It arrives
// as HTTP 500 and is final.
func IsInvalidState(err error) bool {
	return hasCode(err, codeInvalidState)
}

// IsBadRequest reports MLflow's BAD_REQUEST, the code under which it passes
// on what its database refused: a rename onto a name that is taken, a value
// that does not fit its column. The message is the database's own and says
// nothing a caller can rely on, so the caller has to find the cause itself,
// for example by looking the name up.
func IsBadRequest(err error) bool {
	return hasCode(err, codeBadRequest)
}

// IsInvalidParameter reports that MLflow refuses the request for what it
// asks: a value that breaks one of its rules, or a change that something
// else on the server stands against. Under the basic-auth app that is the
// answer to the rename or the delete of a registered model while a role
// holds a permission on exactly its name.
func IsInvalidParameter(err error) bool {
	return hasCode(err, codeInvalidParameter)
}

// IsUnexplained reports MLflow's INTERNAL_ERROR without a message: an error
// of a library under the server that has no text of its own. It is the
// answer about a webhook whose secret the server cannot decrypt.
func IsUnexplained(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.Code == codeInternalError && apiErr.Message == ""
}

// IsCrash reports the 500 page of the web framework: an error that not even
// MLflow's own handling of errors caught. The page gives no reason; only
// the log of the server does.
func IsCrash(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && IsNotMLflow(err) && apiErr.Status == http.StatusInternalServerError
}

// IsFeatureDisabled reports that the server runs without the feature the
// call belongs to. MLflow says so with its own error code, and for the
// routes about workspaces with a 503 in plain text.
func IsFeatureDisabled(err error) bool {
	if hasCode(err, codeFeatureDisabled) {
		return true
	}
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.workspacesOff()
}

// IsNotImplemented reports MLflow's NOT_IMPLEMENTED: the server has the route
// and, as it is started, does not serve it. It is the answer of every route
// of the AI Gateway on a server whose gateway is switched off, and it is
// final: nothing was applied, and the server says the same until it is
// started in another way.
func IsNotImplemented(err error) bool {
	return hasCode(err, codeNotImplemented)
}

// IsUnauthenticated reports that the server wants credentials or rejected
// the ones it got.
func IsUnauthenticated(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.Status == http.StatusUnauthorized
}

// IsPermissionDenied reports that the server knows the user and refuses the
// call. The auth app says so in plain text.
func IsPermissionDenied(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && !apiErr.hostRefused() &&
		(apiErr.Code == codePermissionDenied || apiErr.Status == http.StatusForbidden)
}

// IsHostRefused reports that the server turned the request away because of
// the host name it was addressed to, before it looked at the user or the
// call. MLflow accepts localhost and private addresses unless it is started
// with a list of its own. It says nothing about the user's permissions.
func IsHostRefused(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.hostRefused()
}

// IsRedirect reports a redirect the client did not follow: to another host,
// from https to http, or one that would have turned a write into a read.
func IsRedirect(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.isRedirect()
}

// IsAmbiguousWrite reports that a write may or may not have been applied:
// no answer arrived, or the answer does not say (502, 503, 504; see
// retryable for why MLflow's own 503 is among them), or it is a success in
// words that are not MLflow's (AnswerError). The client does not
// send such a write again. Before the caller reports the failure it has to
// ask the server what it holds: after a create, look the object up by its
// name, or the next run is told that the object the provider made itself
// already exists.
func IsAmbiguousWrite(err error) bool {
	if requestErr, ok := errors.AsType[*RequestError](err); ok {
		return requestErr.isWrite()
	}
	if answerErr, ok := errors.AsType[*AnswerError](err); ok {
		return answerErr.isWrite()
	}
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.mayBeApplied()
}

// IsNotMLflow reports an error answer whose body is not an MLflow error and
// which is none of the plain-text answers MLflow gives itself (the auth
// app's 401 and 403, the host check, workspaces switched off): a route
// the server does not have, a wrong prefix in the tracking URI, or a proxy
// in front of the server speaking for itself.
func IsNotMLflow(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	if !ok || apiErr.Code != "" || apiErr.isRedirect() {
		return false
	}
	if apiErr.workspacesOff() {
		return false
	}
	return apiErr.Status != http.StatusUnauthorized && apiErr.Status != http.StatusForbidden
}

// IsRouteMissing reports a 404 that does not come from MLflow's handlers:
// the server has no such route. It must never be read as "the object is
// gone".
func IsRouteMissing(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && IsNotMLflow(err) && apiErr.Status == http.StatusNotFound
}

// RequestError says that no answer arrived: the connection failed, the
// request timed out or the answer could not be read.
type RequestError struct {
	Method string
	Path   string
	Err    error
	// final marks a failure that another attempt would only repeat.
	final bool
	// reads says that the request changed nothing although it was no GET.
	reads bool
}

// isWrite reports whether the request may have changed something.
func (e *RequestError) isWrite() bool {
	return e.Method != http.MethodGet && !e.reads
}

func (e *RequestError) Error() string {
	text := fmt.Sprintf("%s %s: no answer from the MLflow server: %v", e.Method, e.Path, e.Err)
	if e.isWrite() {
		text += appliedAllTheSame
	}
	return text
}

func (e *RequestError) Unwrap() error {
	return e.Err
}

// AnswerError says that the answer has the status of a success and is not
// what MLflow answers to the call: the login page of a proxy, for example,
// or JSON without the id of what was created. Whoever wrote it, it does not
// tell whether MLflow got the request, so a write that is answered like this
// may have been applied.
type AnswerError struct {
	Method string
	Path   string
	Err    error
	// reads says that the request changed nothing although it was no GET.
	reads bool
}

// unexpected is the AnswerError of a request.
func unexpected(r request, err error) error {
	return &AnswerError{Method: r.method, Path: r.path, Err: err, reads: r.reads}
}

// isWrite reports whether the request may have changed something.
func (e *AnswerError) isWrite() bool {
	return e.Method != http.MethodGet && !e.reads
}

func (e *AnswerError) Error() string {
	text := fmt.Sprintf("%s %s: %v", e.Method, e.Path, e.Err)
	if e.isWrite() {
		text += appliedAllTheSame
	}
	return text
}

func (e *AnswerError) Unwrap() error {
	return e.Err
}
