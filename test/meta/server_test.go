package meta

import (
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
)

// serverScript runs hack/server.sh with a stand-in for docker that prints
// what it was called with, and returns the output and the exit status.
func serverScript(t *testing.T, env []string, args ...string) (string, int) {
	t.Helper()
	bin := t.TempDir()
	fakeTool(t, bin, "docker", `echo "MLFLOW_VERSION=${MLFLOW_VERSION}"; echo "docker $*"`)
	script, err := filepath.Abs(filepath.Join(root, "hack/server.sh"))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(script, args...)
	// Not the repository: the script has to find the compose file itself.
	command.Dir = t.TempDir()
	command.Env = append([]string{"PATH=" + bin + ":/usr/bin:/bin"}, env...)
	output, err := command.CombinedOutput()
	if err == nil {
		return string(output), 0
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("hack/server.sh did not run: %v", err)
	}
	return string(output), exit.ExitCode()
}

// composeFile is the part of test/server/compose.yaml these tests read.
type composeFile struct {
	Services map[string]struct {
		Command     []string          `yaml:"command"`
		Environment map[string]string `yaml:"environment"`
		Profiles    []string          `yaml:"profiles"`
		Ports       []string          `yaml:"ports"`
		Volumes     []string          `yaml:"volumes"`
		ExtraHosts  []string          `yaml:"extra_hosts"`
		Image       string            `yaml:"image"`
		DependsOn   map[string]struct {
			Condition string `yaml:"condition"`
		} `yaml:"depends_on"`
	} `yaml:"services"`
}

func readCompose(t *testing.T) composeFile {
	t.Helper()
	var compose composeFile
	if err := yaml.Unmarshal([]byte(read(t, "test/server/compose.yaml")), &compose); err != nil {
		t.Fatal(err)
	}
	return compose
}

// option returns the value of a `--name=value` argument of a service's
// command, empty when the command has none.
func option(command []string, name string) string {
	for _, argument := range command {
		if value, found := strings.CutPrefix(argument, "--"+name+"="); found {
			return value
		}
	}
	return ""
}

// TestServerScriptStartsAndStopsTheServers: `make server-up` and the
// workflows trust the script to start every server the tests use, with the
// profile the one on PostgreSQL is behind, and to stop all of them.
func TestServerScriptStartsAndStopsTheServers(t *testing.T) {
	t.Parallel()
	compose, err := filepath.Abs(filepath.Join(root, "test/server/compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	prefix := "docker compose --file " + compose + " "
	tests := []struct {
		name       string
		env        []string
		args       []string
		want       []string
		wantStatus int
	}{
		{
			name: "up: every server", env: []string{"MLFLOW_VERSION=3.15.2"}, args: []string{"up"},
			want: []string{
				"MLFLOW_VERSION=3.15.2\n",
				prefix + "--profile pg up --detach --wait --wait-timeout 120 " + strings.ReplaceAll(allServers(), ",", " ") + "\n",
			},
		},
		{
			name: "up: the servers that are named, and no profile without the one that needs it",
			env:  []string{"MLFLOW_VERSION=3.15.2", "SERVER_WAIT_SECONDS=30"}, args: []string{"up", "plain", "auth"},
			want: []string{prefix + "up --detach --wait --wait-timeout 30 plain auth\n"},
		},
		{
			name: "up without a release", args: []string{"up"},
			want: []string{"set MLFLOW_VERSION, for example"}, wantStatus: 1,
		},
		{
			// Without a release too: the servers are stopped by name.
			name: "down", args: []string{"down"},
			want: []string{prefix + "--profile pg down --volumes --remove-orphans\n"},
		},
		{name: "logs", args: []string{"logs", "auth"}, want: []string{prefix + "--profile pg logs auth\n"}},
		{name: "no command", want: []string{"usage: "}, wantStatus: 2},
		{name: "an unknown command", args: []string{"restart"}, want: []string{"usage: "}, wantStatus: 2},
		{name: "gc without a server", args: []string{"gc"}, want: []string{"usage: "}, wantStatus: 2},
		{name: "gc without an experiment", args: []string{"gc", "plain"}, want: []string{"usage: "}, wantStatus: 2},
		{name: "gc with two experiments", args: []string{"gc", "plain", "1", "2"}, want: []string{"usage: "}, wantStatus: 2},
		{name: "gc for a server that is none", args: []string{"gc", "postgres", "1"}, want: []string{"usage: "}, wantStatus: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output, status := serverScript(t, tc.env, tc.args...)
			if status != tc.wantStatus {
				t.Errorf("status %d, want %d:\n%s", status, tc.wantStatus, output)
			}
			for _, want := range tc.want {
				if !strings.Contains(output, want) {
					t.Errorf("the run lacks %q:\n%s", want, output)
				}
			}
			if tc.wantStatus != 0 && strings.Contains(output, "docker ") {
				t.Errorf("the script called docker before it refused:\n%s", output)
			}
		})
	}
}

// TestServerScriptRemovesAnExperimentForGood: `mlflow gc` runs inside the
// container of a server, opens the server's database itself and asks the
// server to remove the artifacts. What it is given has to be what the
// compose file starts that server with: its database, its address with
// the static prefix, and the administrator where the auth app runs. With
// another database it would remove nothing and say so only in its text.
func TestServerScriptRemovesAnExperimentForGood(t *testing.T) {
	t.Parallel()
	compose := readCompose(t)
	for _, server := range acctest.Servers() {
		t.Run(string(server), func(t *testing.T) {
			t.Parallel()
			service, found := compose.Services[string(server)]
			if !found {
				t.Fatalf("test/server/compose.yaml has no service %q", server)
			}
			store := option(service.Command, "backend-store-uri")
			if store == "" {
				t.Fatalf("the command of the service %q has no --backend-store-uri=", server)
			}
			output, status := serverScript(t, nil, "gc", string(server), "12")
			if status != 0 {
				t.Fatalf("status %d:\n%s", status, output)
			}
			line := regexp.MustCompile(`(?m)^docker compose .*$`).FindString(output)
			wantEnd := " " + string(server) + " mlflow gc --backend-store-uri " + store + " --tracking-uri http://127.0.0.1:5000" +
				option(service.Command, "static-prefix") + " --experiment-ids 12"
			if slices.Contains(service.Command, "--enable-workspaces") {
				// The option that makes the command open the database as
				// the server does: without it, the command refuses to start
				// while an experiment is in another workspace.
				wantEnd += " --workspace default"
			}
			if !strings.HasSuffix(line, wantEnd) {
				t.Errorf("the script runs\n  %s\nwant it to end with\n  %s", line, wantEnd)
			}
			if !strings.Contains(line, " --profile pg exec --no-TTY ") {
				t.Errorf("the script runs\n  %s\nwant an exec without a terminal, in every profile", line)
			}
			login := "--env MLFLOW_TRACKING_USERNAME=" + acctest.AdminUsername +
				" --env MLFLOW_TRACKING_PASSWORD=" + acctest.AdminPassword + " "
			if hasLogin, wantLogin := strings.Contains(line, login), server.HasAuth(); hasLogin != wantLogin {
				t.Errorf("the script runs\n  %s\nwith the administrator's login: %t, want %t", line, hasLogin, wantLogin)
			}
			if server.HasAuth() != (option(service.Command, "app-name") == "basic-auth") {
				t.Errorf("the service %q runs the auth app: %t, and its name promises: %t",
					server, !server.HasAuth(), server.HasAuth())
			}
			if password := service.Environment["MLFLOW_AUTH_ADMIN_PASSWORD"]; server.HasAuth() && password != acctest.AdminPassword {
				t.Errorf("the service %q creates its administrator with the password %q, and the tests log in with %q",
					server, password, acctest.AdminPassword)
			}
		})
	}
}

// TestComposeServersAreWhatTheirNamesPromise reads the promises of
// internal/acctest off the commands the compose file starts the servers
// with. The acceptance tests check the same against the running servers;
// this fails without them, on the change that breaks it.
func TestComposeServersAreWhatTheirNamesPromise(t *testing.T) {
	t.Parallel()
	compose := readCompose(t)
	for _, server := range acctest.Servers() {
		service := compose.Services[string(server)]
		if got := slices.Contains(service.Command, "--enable-workspaces"); got != server.HasWorkspaces() {
			t.Errorf("the service %q runs with workspaces: %t, and its name promises: %t", server, got, server.HasWorkspaces())
		}
		store := option(service.Command, "backend-store-uri")
		if got := strings.HasPrefix(store, "postgresql://"); got != server.EnforcesLimits() {
			t.Errorf("the service %q keeps its data in %q, and its name promises a database that enforces the "+
				"length of its columns: %t", server, store, server.EnforcesLimits())
		}
	}
}

// authSettings reads the configuration of the auth app that a service of
// the compose file is started with: the file that is mounted where
// MLFLOW_AUTH_CONFIG_PATH points.
func authSettings(t *testing.T, server acctest.Server, environment map[string]string, volumes []string) map[string]string {
	t.Helper()
	inContainer := environment["MLFLOW_AUTH_CONFIG_PATH"]
	if inContainer == "" {
		t.Fatalf("the service %q runs the auth app without MLFLOW_AUTH_CONFIG_PATH", server)
	}
	for _, volume := range volumes {
		file, mounted := strings.CutSuffix(volume, ":"+inContainer+":ro")
		if !mounted {
			continue
		}
		settings := map[string]string{}
		for line := range strings.SplitSeq(read(t, filepath.Join("test/server", file)), "\n") {
			if key, value, found := strings.Cut(line, "="); found && !strings.HasPrefix(line, ";") {
				settings[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
		return settings
	}
	t.Fatalf("the service %q mounts no file at %s, where its auth app reads its configuration", server, inContainer)
	return nil
}

// TestTestServersAreReachedAsTheyAreStarted holds together what the compose
// file and the tests each say about a server on their own: the port the
// compose file publishes and the address hack/testacc.sh gives the tests,
// with the static prefix; the administrator the auth app creates and the
// one the tests log in as; and the auth app of the one server that checks
// the credentials of every request, as MLflow does by default. The
// acceptance tests fail on each of these too, but only with the servers
// running.
func TestTestServersAreReachedAsTheyAreStarted(t *testing.T) {
	t.Parallel()
	compose := readCompose(t)
	script := read(t, "hack/testacc.sh")
	for _, server := range acctest.Servers() {
		service := compose.Services[string(server)]
		variable := strings.ToUpper(strings.ReplaceAll(string(server), "-", "_"))
		published := regexp.MustCompile(`^127\.0\.0\.1:(\$\{` + variable + `_PORT:-\d+\}):5000$`)
		port := ""
		for _, mapping := range service.Ports {
			if found := published.FindStringSubmatch(mapping); found != nil {
				port = found[1]
			}
		}
		if port == "" {
			t.Errorf("the service %q publishes %v, want its port 5000 on 127.0.0.1:${%s_PORT:-<default>}",
				server, service.Ports, variable)
			continue
		}
		address := "\nexport MLFLOW_ACC_" + variable + `_URL="http://127.0.0.1:` + port +
			option(service.Command, "static-prefix") + "\"\n"
		if !strings.Contains(script, address) {
			t.Errorf("hack/testacc.sh does not give the tests the address the compose file starts %q at: %s",
				server, strings.TrimSpace(address))
		}
		if !server.HasAuth() {
			continue
		}
		settings := authSettings(t, server, service.Environment, service.Volumes)
		if settings["admin_username"] != acctest.AdminUsername || settings["admin_password"] != acctest.AdminPassword {
			t.Errorf("the auth app of %q creates the administrator %q with the password %q, and the tests log in as "+
				"%q with %q", server, settings["admin_username"], settings["admin_password"],
				acctest.AdminUsername, acctest.AdminPassword)
		}
		// With the cache of checked passwords MLflow answers a Bearer token
		// with a 500, where the test of a token expects the refusal.
		if cache, set := settings["auth_cache_ttl_seconds"]; set == server.ChecksEveryLogin() {
			t.Errorf("the auth app of %q keeps checked passwords (auth_cache_ttl_seconds = %q, set: %t), and its "+
				"name promises that it checks every request: %t", server, cache, set, server.ChecksEveryLogin())
		}
	}
}

// receiverPort is the line of test/server/receiver.py with the port the
// receiver listens on.
var receiverPort = regexp.MustCompile(`(?m)^PORT = (\d+)$`)

// TestReceiverIsWhereTheServersAndTheTestsLookForIt: the receiver of the
// webhooks, and of the calls of the AI Gateway to a model, has two
// addresses, one for the test servers and one for the tests, and four files
// that each know a part of them: the receiver, the
// compose file, internal/acctest and hack/testacc.sh. It is no server of a
// lane, so every server has to start it, whichever of them a run has. And
// it runs the image of the servers, so that a run pulls nothing for it.
func TestReceiverIsWhereTheServersAndTheTestsLookForIt(t *testing.T) {
	t.Parallel()
	compose := readCompose(t)
	receiver, found := compose.Services["receiver"]
	if !found {
		t.Fatal("test/server/compose.yaml has no service \"receiver\"")
	}
	listens := receiverPort.FindStringSubmatch(read(t, "test/server/receiver.py"))
	if listens == nil {
		t.Fatal("test/server/receiver.py has no line `PORT = <number>`")
	}
	port := listens[1]

	// The servers call it by its name on their network. A name that is
	// wrong would cost every delivery seven seconds before it fails.
	t.Run("the address inside", func(t *testing.T) {
		source := read(t, "internal/acctest/receiver.go")
		if want := `const receiverInside = "http://receiver:` + port + `"`; !strings.Contains(source, want) {
			t.Errorf("internal/acctest/receiver.go lacks %s", want)
		}
	})
	t.Run("the address outside", func(t *testing.T) {
		published := regexp.MustCompile(`^127\.0\.0\.1:(\$\{RECEIVER_PORT:-\d+\}):` + port + `$`)
		if len(receiver.Ports) != 1 || !published.MatchString(receiver.Ports[0]) {
			t.Fatalf("the receiver publishes %v, want its port %s on 127.0.0.1:${RECEIVER_PORT:-<default>}", receiver.Ports, port)
		}
		want := "\nexport MLFLOW_ACC_RECEIVER_URL=\"http://127.0.0.1:" + published.FindStringSubmatch(receiver.Ports[0])[1] + "\"\n"
		if !strings.Contains(read(t, "hack/testacc.sh"), want) {
			t.Errorf("hack/testacc.sh does not give the tests the address the receiver is published at: %s", strings.TrimSpace(want))
		}
	})
	t.Run("the program", func(t *testing.T) {
		if want := []string{"python", "/receiver.py"}; !slices.Equal(receiver.Command, want) ||
			!slices.Contains(receiver.Volumes, "./receiver.py:/receiver.py:ro") {
			t.Errorf("the receiver runs %v with %v mounted, want test/server/receiver.py", receiver.Command, receiver.Volumes)
		}
	})
	for _, server := range acctest.Servers() {
		service := compose.Services[string(server)]
		if service.DependsOn["receiver"].Condition != "service_started" {
			t.Errorf("the service %q does not start the receiver (depends_on: receiver: condition: service_started)", server)
		}
		if service.Image != receiver.Image {
			t.Errorf("the receiver runs the image %q and the server %q runs %q; a run would pull one more", receiver.Image, server, service.Image)
		}
		// Without plain http and an address of the compose network the
		// servers refuse a webhook to the receiver.
		if schemes := service.Environment["MLFLOW_WEBHOOK_ALLOWED_SCHEMES"]; !slices.Equal(strings.Split(schemes, ","), []string{"http", "https"}) {
			t.Errorf("the server %q calls webhooks under the schemes %q, want http and https", server, schemes)
		}
		if private := service.Environment["MLFLOW_WEBHOOK_ALLOW_PRIVATE_IPS"]; private != "true" {
			t.Errorf("the server %q has MLFLOW_WEBHOOK_ALLOW_PRIVATE_IPS=%q, want true", server, private)
		}
		// And the same for a gateway secret, whose address a release that
		// checks it holds to https and to the public networks: the receiver
		// stands in for a provider of models, and a test that lets a server
		// call a model would otherwise have to name a real one.
		if schemes := service.Environment["MLFLOW_GATEWAY_API_BASE_ALLOWED_SCHEMES"]; !slices.Equal(strings.Split(schemes, ","), []string{"http", "https"}) {
			t.Errorf("the server %q takes the address of a gateway secret under the schemes %q, want http and https", server, schemes)
		}
		if private := service.Environment["MLFLOW_GATEWAY_API_BASE_ALLOW_PRIVATE_IPS"]; private != "true" {
			t.Errorf("the server %q has MLFLOW_GATEWAY_API_BASE_ALLOW_PRIVATE_IPS=%q, want true", server, private)
		}
		// A test learns where a call of a model went only after the server
		// made it. So the address a server would fall back on, for a
		// provider whose endpoints the tests call, is the server itself: a
		// release that did not read the address of the secret would fail
		// the test there, and reach nobody.
		for provider, host := range modelProviderHosts {
			if want := host + ":127.0.0.1"; !slices.Contains(service.ExtraHosts, want) {
				t.Errorf("the server %q has the extra_hosts %v, want %q among them: a call to the provider %q that "+
					"missed the receiver would go to the provider itself", server, service.ExtraHosts, want, provider)
			}
		}
	}
}

// modelProviderHosts names, for each provider of models whose endpoints a
// test may have a server call, the host MLflow calls when the secret of the
// endpoint names no address of its own.
// TestOnlyTheReceiverIsCalledAsAModel holds the tests to these providers,
// and TestReceiverIsWhereTheServersAndTheTestsLookForIt the servers to
// hosts that lead nowhere.
var modelProviderHosts = map[string]string{"openai": "api.openai.com"}
