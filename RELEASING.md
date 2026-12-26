# Releasing

For the owner of the repository. A release is one pull request that
`make release-prepare` writes, and one pushed tag. The tag starts
[release.yml](.github/workflows/release.yml), which checks everything, waits
for an approval, publishes, and then installs what it published.

**A published version is final.** The Terraform Registry and the OpenTofu
registry keep a version as they first read it, and a file that is replaced
later fails the checksum check of everybody who installs it. So a tag is never
moved and never used twice. What is wrong in one version is put right in the
next.

The version is written in two places: the heading of its section in
[CHANGELOG.md](CHANGELOG.md), and the version constraint in
[README.md](README.md). A script writes both. A tag is
`vX.Y.Z`, or `vX.Y.Z-rc.N` for a pre-release (`-alpha.N` and `-beta.N` work
too). Terraform and OpenTofu install a pre-release only for somebody who asks
for exactly that version.

## Setup, once

In this order: several steps need the one before.

### 1. Make the repository public

Both registries read public repositories only. On GitHub Free, Pro and Team
the approval of step 3 exists only for public repositories as well.

The history becomes public with the files, so look through it first.

Then, in the settings of the repository under Security, enable private
vulnerability reporting. [SECURITY.md](SECURITY.md) and the issue forms send
people there, and GitHub has it for public repositories only.

### 2. Make the signing key

A key for the releases of this provider and for nothing else. It has to be
RSA: the Terraform Registry does not accept the elliptic curves that `gpg`
uses by default.

```shell
gpg --quick-generate-key "terraform-provider-mlflow releases <you@example.com>" rsa4096 sign never
gpg --list-secret-keys --keyid-format long     # shows the fingerprint
```

Give it a passphrase from a password manager. Then make a backup on something
that is not this machine, and keep the passphrase somewhere else:

```shell
gpg --armor --export-secret-keys <fingerprint> > release-key.private.asc
gpg --armor --export <fingerprint> > release-key.public.asc
```

The revocation certificate was made together with the key and is
`openpgp-revocs.d/<fingerprint>.rev` in the directory of `gpg`, usually
`~/.gnupg`. It belongs to the backup: it is what declares the key invalid when
the key itself is lost. Delete `release-key.private.asc` after step 3. No file
of the key belongs into the repository.

### 3. Make the environment `release`

In the settings of the repository, under Environments:

1. A new environment with the name `release`.
2. Required reviewers: yourself. Leave "Prevent self-review" off, because the
   one who pushes the tag is the one who approves.
3. Deselect "Allow administrators to bypass configured protection rules".
4. Deployment branches and tags: selected ones only, with one rule for tags,
   `v*`.
5. Two environment secrets: `GPG_PRIVATE_KEY`, the content of
   `release-key.private.asc`, and `PASSPHRASE`. From a shell, without either
   of them on a command line:

   ```shell
   gh secret set GPG_PRIVATE_KEY --env release < release-key.private.asc
   gh secret set PASSPHRASE --env release          # asks for the value
   ```

They are secrets of the environment and not of the repository: a job gets
them only after the approval.

### 4. Protect `main` and the tags

In the settings of the repository, under Rules, two rulesets:

- for the branch `main`: require a pull request, require the checks of the
  workflows Checks, Acceptance and Vulnerabilities to pass, block force pushes,
  restrict deletions;
- for tags `v*`: restrict updates, restrict deletions, block force pushes. A
  tag can then be pushed once and not moved.

Under General, in the section Releases, enable release immutability. GitHub
then refuses every change to the files of a published release and to its tag.
The workflow is made for it: it fills a draft and publishes that.

### 5. Add the key to the Terraform Registry

Sign in on <https://registry.terraform.io> with the GitHub account that owns
the repository. Under User Settings > Signing Keys add the content of
`release-key.public.asc`.

The provider itself is published there after the first release is on GitHub:
the registry wants at least one. That, and the OpenTofu registry, are part of
[the first release](#the-first-release).

## A release

1. On a branch from an up-to-date `main` that has everything the release is
   to have:

   ```shell
   make release-prepare VERSION=v1.2.3
   ```

   It turns what is under "Unreleased" into the section of the release. A
   full release also takes in the sections of its pre-releases, so its notes
   say everything that is new since the last full release. In the README it
   writes the version constraint, and at the first release it takes out the note
   that nothing is published yet. It refuses a
   malformed version, one that does not come after the last, and a release
   with nothing new in it, and changes nothing when it refuses.

2. Read the section as a user would, and edit it: a fix for something that
   only a pre-release had is no news in the full release.
   `make release-notes TAG=v1.2.3` prints what the release page will say: the
   section with each paragraph on one line, because GitHub shows a line break
   of the notes as one, and with its links into the tree as links to the files
   at the tag. The changelog keeps its line breaks.

3. Open a pull request with these two files and nothing else, and merge it when
   its checks are green. Merge nothing after it until the tag is pushed.

4. Tag the merge commit. The commands are one line to the shell, so the tag is
   pushed only when everything before it ended well:

   ```shell
   git switch main && git pull --ff-only &&
     make release-check TAG=v1.2.3 &&
     git tag --annotate v1.2.3 --message v1.2.3 &&
     hack/release.sh tagged v1.2.3 &&
     git push origin v1.2.3
   ```

   Until the push, a tag that is wrong can be deleted with
   `git tag --delete v1.2.3`. After it, the version is spent.

   When the check says that files changed after the release was prepared, revert
   the pull request of the release and begin again with step 1: the section then
   takes in what was merged since. A change that a user can see and that has no
   line under "Unreleased" gets one first.

5. The workflow checks that the tag is on `main` and that the tree is that
   release, runs the unit tests, the repository tests and the acceptance
   tests, compares the generated docs, builds the archives and installs the
   provider from them with Terraform and OpenTofu. Nothing is public yet.

6. The job "Publish" then waits for you, for at most 30 days. Approve it as
   soon as the jobs before it are green, which is about ten minutes after the
   push of the tag. The OpenTofu registry looks at a new tag within about
   twenty minutes. When it finds no files there, it looks again after half an
   hour at the earliest, and then waits twice as long after every look that
   finds none: an hour, two, four, eight. A release that is approved five
   hours after its tag is in that registry almost four hours later.

   It builds the archives again, signs the checksums, and uploads everything
   to a draft. It makes the draft public only when the archives are those that
   were tried before, the signature fits, and GitHub has every file whole. A
   tag with a suffix becomes a pre-release and not the latest release. While
   there are only pre-releases, the page of the repository shows no release
   beside the code, only the number of tags: that place is for the latest one.

7. The last two jobs wait for up to 50 minutes for the version to appear in
   the Terraform Registry and in the OpenTofu registry, install it in an empty
   directory and start it. An `init` that fails although the registry has the
   version is tried again for up to 5 minutes. The release is done when both
   are green.

8. After a full release, the first pull request moves the test of the released
   state to it, before anything else is merged. From now on every user has a
   state that this version wrote, and `TestAccReleasedState` is what fails when a
   change would read such a state differently:

   - set `LastRelease` in `internal/acctest/released.go` to the version, without
     the `v`;
   - add what the release brought to `releasedConfiguration` in
     `internal/provider/released_state_test.go`: every new resource and data
     source, each with every attribute a configuration can set, and each new
     resource a second time with none of them; and the new attributes of what
     was there before. The members of an object inside an attribute count as
     attributes do. The test asks the installed release what it takes, and
     names what the configuration leaves out;
   - an attribute that not every tested MLflow release takes goes into a
     variant of the configuration, which the lanes of the other releases do
     not apply: `scoped` in the same file does that for the target of a budget
     policy, and decides from the release a lane declares. The test is given
     the variants that the lanes of the tested releases apply, so it still
     names what all of them leave out, and a lane of the newest tested release
     has to apply everything on its own;
   - a resource that only an import leaves without the attributes a
     configuration may leave out, as a user without a password is, is made by
     the test behind Terraform's back and brought in by an `import` block of
     the configuration: no plan creates one;
   - a resource that a place of the test cannot have is left out of that place:
     `on` in the same file gives the users, the roles and the workspaces to the
     place whose server runs the basic-auth app with workspaces, and the test
     is given the configurations of every place;
   - take out of `upgraded`, in the same file, the entries for the schema
     versions that this release has. The test names each of them;
   - run `make server-up testacc server-down`, once more with `TF_CLI=tofu`. The
     test installs the version from the registry of the CLI, so it passes only
     when step 7 did.

   The pull request of the release itself cannot do this: no registry has the
   version yet, and `make release-check` refuses a tree in which more than the
   changelog and the README changed. A pre-release moves nothing. When the step
   is forgotten, `make test` fails in the pull request that prepares the next
   release, or the first pre-release of it, and that pull request is then
   closed until the step is done.

## The first release

The first release is a pre-release, because the first run through both
registries is the one that finds what nobody thought of.

1. Finish the setup above.
2. Release `v0.1.0-rc.1` with the steps above, up to the green job "Publish".
   The two jobs after it wait meanwhile, and fail if the next steps take
   longer than they wait. That does no harm: start them again later.
3. Terraform Registry: Publish > Provider, and choose the repository. The
   category is Data Management, where comparable providers are. This makes
   the webhook that announces every later release.
4. OpenTofu registry: two forms, in a browser. An issue that was made with
   `gh` or through the API is not processed and is closed.
   1. [Submit new Provider](https://github.com/opentofu/registry/issues/new?template=provider.yml)
      with `jamalshahverdiev/terraform-provider-mlflow`. It needs a published
      release to look at.
   2. Right after it,
      [Submit new Provider Signing Key](https://github.com/opentofu/registry/issues/new?template=provider_key.yml)
      with the namespace `jamalshahverdiev`, the provider `mlflow` and the
      content of `release-key.public.asc`. The box about a public membership
      is required, also for an account that is no organization. The form
      warns that the key has signed no provider the registry knows, which is
      so until the first form is merged, and goes on all the same.

   Each form is answered within minutes: a comment says that the submission
   was validated, and names the pull request that was made of it. The
   maintainers of the registry look at both pull requests. The provider is in
   the registry when they have merged them.
5. In the run of the release, start the two jobs again that install from the
   registries. Both have to be green.
6. Try the pre-release once on a server of your own.
7. Release `v0.1.0`. Its section is made from that of the pre-release, also
   when nothing changed in between. If only the approval of the OpenTofu
   maintainers is missing, the release does not have to wait for it: that
   registry reads the older tags when it takes the provider in.

## When something goes wrong

A run can be started again for 30 days, whole or one job of it, with "Re-run
jobs" on its page. It uses the commit of the tag, never a newer one.

### A check fails before anything is published

Where the cause is not in the commit (a download, a runner), start the failed
jobs again.

Where it is in the commit, the tag is spent and the version with it. That version
never existed for a user, so the changelog must not have it:

1. Revert the pull request of the release, with the button "Revert" on its page.
   That puts its lines under "Unreleased" again, brings back the sections of the
   pre-releases it took in, and takes the README back.
2. Fix the cause on `main`.
3. Prepare the next number.

### "Publish" stops half way

Start it again. It looks first at what GitHub has:

- A draft is thrown away and made anew. No registry sees a draft.
- A release that is public is not touched. The job ends well when the release
  has every file, with the checksums that were checked.
- A release that is public and lacks something, or has another file in its place,
  ends the job with an error. Do not repair it, because a registry may have read
  it. Release the next version.

"GPG_PRIVATE_KEY or PASSPHRASE is empty" means that a secret is missing in the
environment `release`, or that it is a secret of another environment.

"The archives are not the ones that were tried before" means that two builds
of the same commit differ. Nothing is public. Start the whole run again; if it
happens twice, the build is no longer reproducible and that has to be fixed
first.

### A version does not appear in the Terraform Registry

The release is public and valid, and the registry was not told of it, or
refused it. Leave the tag and the release alone.

1. Look at the release page for the seven zip archives, the manifest, the
   checksums and the signature, and in the registry under User Settings >
   Signing Keys for the key.
2. In the settings of the repository, under Webhooks, delete every webhook for
   `registry.terraform.io`. In the settings of the provider in the registry
   press Resync, which makes a new one.
3. Start the job "Install from the Terraform Registry" again.
4. If that does not help, write to terraform-registry@hashicorp.com with the
   name of the provider and the version.

### A version does not appear in the OpenTofu registry

This registry needs no webhook, and nothing has to be sent to it: it looks at
the tags of the repository by itself. A tag that it found without files it
looks at again later, and waits twice as long each time. Its file for the
provider, `providers/j/jamalshahverdiev/mlflow.json` in the repository
`opentofu/registry` on GitHub, says where it is: under `versions_errors` there
is an entry for each look that found no files, with its time. With one entry
the next look is half an hour after it at the earliest, with two an hour, with
three two hours, with four four hours. The entries go when the version is
taken in, and the registry lists it some minutes after that.

Start the job again then. Where it says that no signature was checked, the
registry has the provider and not its key: see the second form above.

The registry answers through a cache that keeps every answer for 20 minutes
(`cache-control: max-age=1200`), also the answer that a file does not exist.
So the list of the versions and the address of a download do not change at the
same moment for whoever asks, and either can be the first: by 20 minutes, when
the other one was asked for before the registry had it. `tofu init` needs
both, and the job waits for both. With v0.3.0 the job was still answered that
the version had no package half an hour after the release was public, and was
given the package four minutes later.

### A registry lists a version and the CLI does not install it

The two jobs ask a registry what the CLI is going to ask it, and start the CLI
when the registry lists the version and offers its package. An `init` that
fails all the same is tried again by the job itself, every 30 seconds and 10
times in all, with a line in the log for each try. The job does not read what
the CLI said: a registry answers a version that is on its way as one that does
not exist, as one without a package for the platform, or as one without
checksums. When the tries are used up, the log has what the last `init` said.
Start the job again.

- The Terraform Registry answers the list of versions through a cache
  (`cache-control: max-age=30, stale-while-revalidate=1800`): for half an hour
  it may give out the list from before while it fetches the new one. It keeps
  one copy for a request that takes a compressed answer, as both CLIs send
  it (`Accept-Encoding: gzip`), and another for one that does not, and renews
  each on its own. With v0.3.0 the script asked for the second: it was given
  the list with the version, and `terraform init`, 84 milliseconds later, one
  without it: `no available releases match the given constraints`. The job
  that was started again half an hour later installed. The script now asks as
  the CLIs do, and waits for the copy that they are given. An `init` that
  says the same in a job that was started again an hour later is no delay:
  write to terraform-registry@hashicorp.com with the name of the provider,
  the version and the output.
- The OpenTofu registry has every answer in the cache of the section above,
  for 20 minutes. The job asks for the list and for the package for Linux on
  amd64, which is what it runs on, and `tofu init` asks the registry for the
  same two. An `init` that fails after them was given another answer, or
  could not fetch the files of the release from GitHub, where both registries
  send the CLI for them. An `init` that still fails in a job that was started
  again an hour later is no delay of the cache: look at what the last `init`
  said, and at the release on GitHub for the file it names. Where the release
  has the file, open an issue in the repository `opentofu/registry` with the
  name of the provider, the version and the output.

What fails after an `init` that worked is not tried again, because no wait
changes it: a version that was installed without a checked signature, a
provider that does not start, and data sources and resources that are not
those of the tag. For the first, the registry lacks the key, as the section
about the OpenTofu registry says. For the other two, see [A published version
is broken](#a-published-version-is-broken).

Both checks run outside GitHub too, in a checkout of the tag:
`hack/verify-release.sh v1.2.3`, with `terraform` or `tofu` after it for one
registry.

### A published version is broken

Release the next version, and say in its notes what was wrong with the last
one. Do not delete the release and do not replace its files: lock files and
pipelines refer to it.

The OpenTofu registry removes a version only in exceptional cases, such as
malicious code or a secret in the archive, on
[request](https://github.com/opentofu/registry/issues/new?template=version-removal-request.yml).
For the Terraform Registry, write to its support address.

### The signing key is lost

What is published stays valid. Make a new key as in the setup, replace the two
secrets, and add the new public key in both registries. Keep the old public key
there: the versions it signed are checked against it.

### The signing key leaked

1. Delete both secrets of the environment `release`, and reject a run that
   waits for an approval.
2. Compare the releases on GitHub with the runs of the workflow: is there one
   that you did not make?
3. Make a new key and add it in both registries, as above.
4. Write to the support of the Terraform Registry, and say which versions are
   yours. The OpenTofu registry names a compromised key as a reason for which
   it may remove a version; its form is linked above.
5. Revoke the old key with its certificate, wherever you published it. `gpg`
   put a colon before the first line of the certificate, so that nobody imports
   it by mistake, and does not read the file until the colon is gone:

   ```shell
   sed 's/^:-----BEGIN/-----BEGIN/' <fingerprint>.rev | gpg --import
   ```
6. Release a new version, signed with the new key, and say in its notes what
   happened.

## Trying it without publishing

```shell
make release-config                  # the configuration of goreleaser
make release-snapshot                # the archives, from whatever is checked out
make release-try                     # installs the provider from them with Terraform
make release-try TF_CLI=tofu         # and with OpenTofu
```

CI runs these four for every change. In a checkout of a tag
`hack/publish-release.sh --dry-run v1.2.3` does all of the job "Publish" but
the upload. It needs `GPG_PRIVATE_KEY` and `PASSPHRASE` in the environment;
use a throwaway key.
