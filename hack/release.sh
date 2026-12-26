#!/usr/bin/env bash
# The version of a release is written in CHANGELOG.md, as the heading of its
# section, and in README.md, as the version constraint that users copy. This
# script writes both and compares them with a tag. `make release-prepare`,
# `make release-check` and `make release-notes` call it, and so does
# .github/workflows/release.yml.
#
#   hack/release.sh prepare <tag>
#       Make a section of the release out of what is under "Unreleased", and
#       leave that heading, empty, for what comes next. A full release also
#       takes in the sections of its pre-releases: its notes say everything
#       that is new since the last full release. In the README it writes the
#       version constraint and takes out the note that nothing is published
#       yet. Review the result and bring it to main. Whatever it refuses, it
#       has changed nothing.
#
#   hack/release.sh check <tag>
#       Fail unless the tree is the release the tag names, with nothing in it
#       that is not committed, and nothing that changed after it was prepared.
#
#   hack/release.sh tagged <tag>
#       Fail unless the tag is on the commit that is checked out and that
#       commit is part of main, as the remote "origin" was last fetched.
#
#   hack/release.sh notes <tag>
#       Print the section of the release, for the release page: each
#       paragraph on one line, and each link into the tree as a link to the
#       file at the tag.
#
# A tag is vX.Y.Z, or vX.Y.Z-rc.N for a pre-release (also -alpha.N, -beta.N).
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

CHANGELOG=CHANGELOG.md
README=README.md

# The one line of the README with a version in it, and how the note starts
# that is true until the first release. The note ends at an empty line.
CONSTRAINT='^( +version = )"([^"]*)"$'
NOTE='^> Nothing is published yet\.'

# Semantic versions, with the suffixes this project uses and no others: what
# comes after what is then a question without special cases.
NUMBER='(0|[1-9][0-9]{0,5})'
TAG="v${NUMBER}\\.${NUMBER}\\.${NUMBER}(-(alpha|beta|rc)\\.[1-9][0-9]{0,5})?"

die() {
  echo "release: $*" >&2
  exit 1
}

require_tag() {
  [[ "$1" =~ ^${TAG}$ ]] || die "the version has to be a tag such as v1.2.3 or v1.2.3-rc.1, got '$1'"
}

is_prerelease() { [[ "$1" == *-* ]]; }

# later <a> <b>: the tag a comes after the tag b. The three numbers decide,
# then the suffix: alpha, beta, rc, and last of all the release without one.
later() {
  local -a a b
  IFS=.- read -r -a a <<< "${1#v}"
  IFS=.- read -r -a b <<< "${2#v}"
  local i
  for i in 0 1 2; do
    if ((a[i] != b[i])); then
      ((a[i] > b[i]))
      return
    fi
  done
  local a_kind="${a[3]:-release}" b_kind="${b[3]:-release}" kind
  if [ "${a_kind}" != "${b_kind}" ]; then
    for kind in alpha beta rc release; do
      if [ "${kind}" = "${b_kind}" ]; then return 0; fi
      if [ "${kind}" = "${a_kind}" ]; then return 1; fi
    done
  fi
  ((${a[4]:-0} > ${b[4]:-0}))
}

# section <heading>: the lines of the changelog between "## <heading>" and
# the next heading of that level, without blank lines at either end.
section() {
  awk -v want="## $1" '
    $0 == want { inside = 1; next }
    /^## / { inside = 0 }
    inside && NF { printf "%s%s\n", (started ? blank : ""), $0; started = 1; blank = ""; next }
    inside { blank = blank "\n" }
  ' "${CHANGELOG}"
}

# load_changelog sets `released`, the tags the changelog has sections for,
# newest first, and refuses a changelog it cannot read.
released=()
load_changelog() {
  local headings heading
  headings="$(grep '^## ' "${CHANGELOG}")" || die "${CHANGELOG} has no section '## Unreleased'"
  released=()
  while IFS= read -r heading; do
    if [[ ! "${heading}" =~ ^\#\#\ ${TAG}$ ]]; then
      die "${CHANGELOG} has the heading '${heading}', which is no tag such as v1.2.3 or v1.2.3-rc.1"
    fi
    heading="${heading#\#\# }"
    if [ "${#released[@]}" -gt 0 ] && ! later "${released[-1]}" "${heading}"; then
      die "${CHANGELOG} has ${heading} below ${released[-1]}: the newest release comes first, and each one once"
    fi
    released+=("${heading}")
  done < <(tail --lines=+2 <<< "${headings}" | sed '/^$/d')
  [ "${headings%%$'\n'*}" = "## Unreleased" ] ||
    die "the first section of ${CHANGELOG} has to be '## Unreleased', not '${headings%%$'\n'*}'"
}

# constraint is what the README tells users to write for the releases the
# changelog has: the newest full release and its patches. While there are only
# pre-releases it is the newest of them, alone, because a CLI installs a
# pre-release for nobody who does not name it exactly.
constraint() {
  local name
  for name in "${released[@]}"; do
    if ! is_prerelease "${name}"; then
      echo "~> ${name#v}"
      return
    fi
  done
  echo "${released[0]#v}"
}

require_readme() {
  [ "$(grep -cE "${CONSTRAINT}" "${README}")" = 1 ] ||
    die "${README} has to have exactly one line 'version = \"...\"', for the version constraint"
}

prepare() {
  local tag="$1"
  require_tag "${tag}"
  require_readme
  load_changelog
  if [ "${#released[@]}" -gt 0 ]; then
    later "${tag}" "${released[0]}" ||
      die "the newest release in ${CHANGELOG} is ${released[0]}: the next one comes after it, and ${tag} does not"
  fi

  # The sections that become the section of the release.
  local -a taken=(Unreleased)
  local name
  if ! is_prerelease "${tag}"; then
    for name in "${released[@]}"; do
      if ! is_prerelease "${name}"; then break; fi
      taken+=("${name}")
    done
  fi
  local text="" part
  for name in "${taken[@]}"; do
    part="$(section "${name}")"
    if [ -n "${part}" ]; then
      text+="${part}"$'\n'
    fi
  done
  [ -n "${text}" ] ||
    die "there is nothing under 'Unreleased' in ${CHANGELOG}: a release says what is new in it"

  # What stays as it is: everything above "Unreleased", and everything from
  # the first section on that was not taken.
  local before after="" kept="${released[${#taken[@]} - 1]:-}"
  before="$(sed '/^## Unreleased$/,$d' "${CHANGELOG}")"
  if [ -n "${kept}" ]; then
    after=$'\n'"$(awk -v from="## ${kept}" '$0 == from { found = 1 } found' "${CHANGELOG}")"$'\n'
  fi
  printf '%s\n\n## Unreleased\n\n## %s\n\n%s%s' "${before}" "${tag}" "${text}" "${after}" > "${CHANGELOG}"

  load_changelog
  local readme
  readme="$(sed -E -e "s/${CONSTRAINT}/\\1\"$(constraint)\"/" -e "/${NOTE}/,/^\$/d" "${README}")"
  printf '%s\n' "${readme}" > "${README}"

  check_changelog "${tag}"
  check_readme
  echo "release: ${CHANGELOG} has the section ${tag}, and ${README} the constraint \"$(constraint)\"."
  echo "release: read it as a user would, and bring it to main through a pull request."
}

# check_changelog fails unless the changelog is that of the release.
check_changelog() {
  local tag="$1"
  load_changelog
  [[ " ${released[*]} " == *" ${tag} "* ]] ||
    die "${CHANGELOG} has no section '## ${tag}': make release-prepare VERSION=${tag} writes it"
  [ "${released[0]}" = "${tag}" ] || die "the newest release in ${CHANGELOG} is ${released[0]}, not ${tag}"
  [ -n "$(section "${tag}")" ] || die "the section ${tag} of ${CHANGELOG} is empty"
  [ -z "$(section Unreleased)" ] ||
    die "${CHANGELOG} has changes under 'Unreleased' that the notes of ${tag} would not name"
  if ! is_prerelease "${tag}" && [ "${#released[@]}" -gt 1 ] && is_prerelease "${released[1]}"; then
    die "${CHANGELOG} still has the section ${released[1]}: the notes of ${tag} would not name its changes"
  fi
}

# check_readme fails unless the README is that of the releases the changelog
# has.
check_readme() {
  require_readme
  local found
  found="$(sed -nE "s/${CONSTRAINT}/\2/p" "${README}")"
  [ "${found}" = "$(constraint)" ] ||
    die "${README} has the version constraint \"${found}\", and make release-prepare writes \"$(constraint)\""
  if grep -qE "${NOTE}" "${README}"; then
    die "${README} says that nothing is published yet"
  fi
}

# check_prepared fails when anything but the changelog and the README changed
# since the section of the release was written. Such a change reached main
# after the release was prepared, and nothing makes the notes name it. The
# latest commit with the heading in its diff is the one that wrote it.
check_prepared() {
  local tag="$1" prepared later
  prepared="$(git log --max-count=1 --format=%H -G "^## ${tag//./\\.}\$" -- "${CHANGELOG}")"
  [ -n "${prepared}" ] || die "no commit wrote the heading of ${tag} in ${CHANGELOG}: is this the whole history?"
  later="$(git diff --name-only "${prepared}" HEAD -- . ":!${CHANGELOG}" ":!${README}")"
  [ -z "${later}" ] || die "these files changed after ${tag} was prepared, and its notes may not say so:
${later}
Revert the pull request of the release, and prepare ${tag} again from main as it is now."
}

check() {
  local tag="$1" changes
  require_tag "${tag}"
  check_changelog "${tag}"
  check_readme
  changes="$(git status --porcelain)" || die "this is no git repository: what is released is a commit"
  [ -z "${changes}" ] || die "the tree has changes that are not committed, which a tag would not have:
${changes}"
  check_prepared "${tag}"
  echo "release: the tree is the release ${tag}."
}

tagged() {
  local tag="$1" commit
  require_tag "${tag}"
  commit="$(git rev-parse --verify --quiet "refs/tags/${tag}^{commit}")" || die "there is no tag ${tag}"
  [ "${commit}" = "$(git rev-parse HEAD)" ] || die "the tag ${tag} is not on the commit that is checked out"
  git merge-base --is-ancestor "${commit}" refs/remotes/origin/main ||
    die "the tag ${tag} is on a commit that is not part of main"
  if git show-ref --verify --quiet "refs/remotes/origin/${tag}"; then
    die "there is a branch named ${tag}: the Terraform Registry wants no branch with the name of a tag"
  fi
  echo "release: ${tag} is on the commit ${commit} of main."
}

# joined makes one line of each paragraph of a text in Markdown. GitHub shows
# every line break in the body of a release as a break, and the changelog is
# wrapped as a file is: sent as it is, each entry is a column of short lines
# on the release page. A line that goes on with the text of the line before
# it is put behind that line, whatever its indentation. Everything else comes
# through as it is: a line that starts something of its own (an item of a
# list, a heading, a quote, a row of a table, a line of HTML, the definition
# of a link), a fenced block and an indented one, and a line break that the
# text asks for with two spaces or a backslash at the end of a line. Whatever
# follows a quote, a row of a table or a line of HTML is left alone up to the
# next empty line, item of a list or heading, and a line that looks like the
# start of something is taken for one: the page then has the break that it
# would have had. Two forms are not seen for what they are, and no section
# has had either. A block of HTML that goes on behind an empty line, as one
# of <pre> does, has its lines behind that one joined. And the head of a
# table that is written without a bar in front, right behind a line of a
# paragraph, is put behind that line.
joined() {
  awk '
    # width is the number of columns of an indentation, a tab going to the
    # next multiple of four.
    function width(space,   columns, i) {
      columns = 0
      for (i = 1; i <= length(space); i++) {
        columns += substr(space, i, 1) == "\t" ? 4 - columns % 4 : 1
      }
      return columns
    }
    # run is how often the first character of a text is repeated at its start.
    function run(text,   n) {
      n = 1
      while (substr(text, n + 1, 1) == substr(text, 1, 1)) n++
      return n
    }
    # listed says whether a line without its indentation begins an item of a
    # list, and headed whether it is a heading.
    function listed(text) {
      return text ~ /^([-*+]|[0-9]+[.)])([ \t]|$)/
    }
    function headed(text) {
      return text ~ /^#+([ \t]|$)/
    }
    # starts says whether a line without its indentation begins something
    # other than the text of a paragraph. The last but one is a line of
    # nothing but the characters of a rule, of the line under a heading and
    # of the line under the head of a table.
    function starts(text) {
      return listed(text) || headed(text) || text ~ /^[>|<]/ || text ~ /^[-=_*|: \t]+$/ || text ~ /^\[[^]]*\]:/
    }
    function flush() {
      if (holding) print held
      holding = 0
    }
    # hold keeps a line back that the next one may go on with.
    function hold(line) {
      flush()
      held = line
      holding = 1
    }
    # alone prints a line that nothing is put behind.
    function alone(line) {
      flush()
      print line
    }
    {
      text = $0
      sub(/^[ \t]+/, "", text)
      indent = width(substr($0, 1, length($0) - length(text)))
    }
    # A fenced block ends with a fence of its own character that is as long
    # as the one it began with, and indented as a fence is.
    fence != "" {
      print
      if (substr(text, 1, 1) == fence && run(text) >= fenced && indent < fencedAt + 4 &&
        substr(text, run(text) + 1) ~ /^[ \t]*$/) fence = ""
      next
    }
    text == "" {
      alone("")
      quiet = 0
      next
    }
    text ~ /^(```|~~~)/ {
      alone($0)
      fence = substr(text, 1, 1); fenced = run(text); fencedAt = indent
      next
    }
    # An item of a list and a heading end a quote and a table, in Markdown
    # and here: the entries of a changelog have no empty line between them,
    # and every entry behind one with a table would stay as it is wrapped.
    quiet && !listed(text) && !headed(text) {
      print
      next
    }
    {
      quiet = 0
    }
    # The text of a paragraph goes on, unless the line before asked for a
    # line break.
    holding && !starts(text) {
      if (held ~ /(  |\\)$/) {
        hold($0)
      } else {
        sub(/[ \t]+$/, "", held)
        held = held " " text
      }
      next
    }
    {
      # inner holds where the text of each item of a list begins, for the
      # items that this line is inside of. A line that is four columns
      # further in than that, and goes on with no paragraph, is one of an
      # indented block.
      while (depth > 0 && indent < inner[depth]) depth--
      if (indent >= (depth > 0 ? inner[depth] : 0) + 4) {
        alone($0)
        next
      }
      rest = text
      at = indent
      item = 0
      while (listed(rest)) {
        item = 1
        marker = rest
        sub(/[ \t].*$/, "", marker)
        rest = substr(rest, length(marker) + 1)
        gap = rest
        sub(/[^ \t].*$/, "", gap)
        # More than four columns behind a marker are an indented block, in
        # an item whose text begins one column behind the marker.
        block = width(gap) > 4
        at += length(marker) + (gap == "" || block ? 1 : width(gap))
        inner[++depth] = at
        rest = block ? "" : substr(rest, length(gap) + 1)
      }
      if (item && rest ~ /^(```|~~~)/) {
        alone($0)
        fence = substr(rest, 1, 1); fenced = run(rest); fencedAt = at
      } else if (item && (rest == "" || starts(rest))) {
        alone($0)
        quiet = rest ~ /^[>|<]/
      } else if (item) {
        hold($0)
      } else if (starts(text)) {
        alone($0)
        quiet = !headed(text)
      } else {
        hold($0)
      }
    }
    END { flush() }
  '
}

# The notes are read on the release page. There a link into the tree leads
# nowhere: "](docs/index.md)" becomes a link to that file as the tag has it.
# A link with a scheme and one to a heading stay as they are. And there a
# line break of the changelog is a break in the middle of a sentence: see
# joined. The lines are joined first, so that a link whose text was wrapped
# is one line when it is rewritten.
notes() {
  local tag="$1" base
  require_tag "${tag}"
  base="$(sed -nE 's#^module (github\.com/[^/ ]+/[^/ ]+)$#https://\1#p' go.mod)"
  [ -n "${base}" ] || die "go.mod names no module on github.com: the links of the notes cannot be written"
  [ -n "$(section "${tag}")" ] || die "${CHANGELOG} has no section '## ${tag}', or an empty one"
  section "${tag}" | joined |
    sed -E "s|\]\(([A-Za-z0-9.][A-Za-z0-9_./-]*(#[A-Za-z0-9_.-]*)?)\)|](${base}/blob/${tag}/\1)|g"
}

case "$#:${1:-}" in
  2:prepare | 2:check | 2:tagged | 2:notes) "$1" "$2" ;;
  *) die "usage: hack/release.sh prepare|check|tagged|notes <tag>" ;;
esac
