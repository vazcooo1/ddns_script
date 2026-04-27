#!/usr/bin/env bash
# release.sh — cut a versioned release of ddns-service.
#
# Usage:
#   ./scripts/release.sh v0.1.0
#   ./scripts/release.sh v0.1.0 --dry-run        # build + tar but don't tag/push/upload
#   ./scripts/release.sh v0.1.0 --no-push        # tag locally but don't push
#   ./scripts/release.sh v0.1.0 --commit-pending # auto-commit a clean WIP before tagging
#
# What it does:
#   1. Validates the version arg (vMAJOR.MINOR.PATCH[-suffix]).
#   2. Pre-flight: on main branch, working tree clean (or --commit-pending),
#      `go` ≥ 1.26. (`gh` is optional — used only for upload.)
#   3. Runs `go test ./...` and `GOOS=windows go vet ./...`.
#   4. Builds three binaries with -ldflags: linux/amd64, linux/arm64, windows/amd64.
#   5. Tars/zips them with the install scripts + unit template.
#   6. Computes SHA-256 sums.
#   7. Creates and pushes the git tag.
#   8. If `gh` CLI is installed AND authenticated: creates the GitHub release
#      and uploads assets. Otherwise: prints the URL to upload assets
#      manually via the web UI.
#
# Binaries are NOT committed to git. They live as GitHub Release assets.

set -euo pipefail

# --- args --------------------------------------------------------------------

VERSION="${1:-}"
shift || true
DRY_RUN=false
NO_PUSH=false
COMMIT_PENDING=false
for arg in "$@"; do
    case "$arg" in
        --dry-run)        DRY_RUN=true ;;
        --no-push)        NO_PUSH=true ;;
        --commit-pending) COMMIT_PENDING=true ;;
        *) echo "unknown flag: $arg" >&2; exit 2 ;;
    esac
done

if [[ -z "$VERSION" ]]; then
    echo "usage: $0 vMAJOR.MINOR.PATCH[-suffix] [--dry-run] [--no-push] [--commit-pending]" >&2
    exit 2
fi
if ! [[ "$VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?$ ]]; then
    echo "invalid version $VERSION (expected vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-suffix)" >&2
    exit 2
fi

# --- environment -------------------------------------------------------------

REPO="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO"

# Make sudo-aware Go reachable here too (mirrors install.sh).
export PATH="/usr/local/go/bin:${HOME}/go/bin:$PATH"

need() { command -v "$1" >/dev/null || { echo "missing: $1" >&2; exit 1; }; }
need go
need git
need tar
need zip
need sha256sum

GO_OK=$(go version | awk '{print $3}' | sed 's/go//' | awk -F. '{ if ($1>1 || ($1==1 && $2>=26)) print "ok" }')
[[ "$GO_OK" == "ok" ]] || { echo "go >= 1.26 required" >&2; exit 1; }

# gh is optional — only used to auto-upload release assets.
HAVE_GH=false
if ! $DRY_RUN && command -v gh >/dev/null && gh auth status >/dev/null 2>&1; then
    HAVE_GH=true
fi

# Resolve the GitHub URL of origin so we can print a useful upload link
# when gh isn't available. Accepts both git@github.com:user/repo.git and
# https://github.com/user/repo.git.
GH_URL=$(git remote get-url origin 2>/dev/null | \
    sed -E -e 's#^git@github\.com:#https://github.com/#' \
           -e 's#\.git$##' || true)

# --- branch + tree state -----------------------------------------------------

BRANCH=$(git rev-parse --abbrev-ref HEAD)
[[ "$BRANCH" == "main" ]] || { echo "must release from main, currently on $BRANCH" >&2; exit 1; }

if [[ -n "$(git status --porcelain)" ]]; then
    if $COMMIT_PENDING; then
        git add -A
        git commit -m "Release prep for $VERSION"
    else
        echo "working tree is dirty; commit/stash first or pass --commit-pending" >&2
        git status --short >&2
        exit 1
    fi
fi

if git rev-parse "$VERSION" >/dev/null 2>&1; then
    echo "tag $VERSION already exists" >&2
    exit 1
fi

# --- tests -------------------------------------------------------------------

echo ">> running tests..."
go test ./...
go vet ./...
GOOS=windows go vet ./...

# --- build -------------------------------------------------------------------

COMMIT=$(git rev-parse --short HEAD)
BUILT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS="-s -w -X main.buildVersion=$VERSION -X main.buildCommit=$COMMIT -X main.buildDate=$BUILT"

DIST="$REPO/dist/$VERSION"
rm -rf "$DIST"
mkdir -p "$DIST"

build_one() {
    local goos="$1" goarch="$2" ext="${3:-}"
    local stem="ddns-service-$goos-$goarch"
    local out="$DIST/$stem/ddns-service$ext"
    mkdir -p "$DIST/$stem"
    echo ">> building $goos/$goarch..."
    GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
        go build -trimpath -ldflags "$LDFLAGS" -o "$out" ./cmd/ddns-service
}

build_one linux   amd64
build_one linux   arm64
build_one windows amd64 .exe

# Bundle the install scripts + unit template alongside the Linux binaries.
for arch in amd64 arm64; do
    cp -r "$REPO/scripts" "$DIST/ddns-service-linux-$arch/"
    # don't ship release.sh in the release tarball — it's a maintainer tool
    rm -f "$DIST/ddns-service-linux-$arch/scripts/release.sh"
    ( cd "$DIST" && tar czf "ddns-service-linux-$arch.tar.gz" "ddns-service-linux-$arch" )
done

# Bundle the PowerShell installers alongside the Windows binary.
cp -r "$REPO/scripts" "$DIST/ddns-service-windows-amd64/"
rm -f "$DIST/ddns-service-windows-amd64/scripts/release.sh"
rm -f "$DIST/ddns-service-windows-amd64/scripts/install.sh"
rm -f "$DIST/ddns-service-windows-amd64/scripts/uninstall.sh"
rm -f "$DIST/ddns-service-windows-amd64/scripts/ddns-service.service.tmpl"
( cd "$DIST" && zip -qr "ddns-service-windows-amd64.zip" "ddns-service-windows-amd64" )

# --- checksums ---------------------------------------------------------------

( cd "$DIST" && sha256sum ddns-service-linux-amd64.tar.gz \
                          ddns-service-linux-arm64.tar.gz \
                          ddns-service-windows-amd64.zip > SHA256SUMS )

echo ">> built artifacts:"
ls -la "$DIST"/*.tar.gz "$DIST"/*.zip "$DIST"/SHA256SUMS

# --- dry-run early-exit ------------------------------------------------------

if $DRY_RUN; then
    echo ">> --dry-run: stopping before tag/push/upload."
    echo "   artifacts at $DIST"
    exit 0
fi

# --- tag + push --------------------------------------------------------------

git tag -a "$VERSION" -m "Release $VERSION"
if $NO_PUSH; then
    echo ">> --no-push: tag created locally but not pushed."
else
    git push origin main
    git push origin "$VERSION"
fi

# --- gh release --------------------------------------------------------------

NOTES="Release $VERSION

Built from commit \`$COMMIT\` on $BUILT.

## Install

### Linux

\`\`\`bash
curl -L https://github.com/vazcooo1/ddns_script/releases/download/$VERSION/ddns-service-linux-amd64.tar.gz | tar xz
cd ddns-service-linux-$VERSION
sudo ./scripts/install.sh
sudo ddns-service setup
sudo systemctl enable --now ddns-service
\`\`\`

### Windows

Download \`ddns-service-windows-amd64.zip\`, unzip, run setup, then \`scripts\\install-service.ps1\` from an elevated shell.

### Verify checksums

\`\`\`
sha256sum -c SHA256SUMS
\`\`\`
"

if $NO_PUSH; then
    echo ">> --no-push: tag created locally; not publishing release."
    echo "   when ready: push the tag, then upload these files via the GitHub web UI:"
    ls "$DIST"/*.tar.gz "$DIST"/*.zip "$DIST"/SHA256SUMS
    exit 0
fi

if $HAVE_GH; then
    gh release create "$VERSION" \
        --title "$VERSION" \
        --notes "$NOTES" \
        "$DIST/ddns-service-linux-amd64.tar.gz" \
        "$DIST/ddns-service-linux-arm64.tar.gz" \
        "$DIST/ddns-service-windows-amd64.zip" \
        "$DIST/SHA256SUMS"
    echo ">> Released $VERSION via gh CLI."
else
    cat <<EOF

>> Tag $VERSION pushed. The 'gh' CLI is not available, so the release page
   was not created automatically. Finish in the browser:

     1. Open: ${GH_URL:-https://github.com/<your-user>/<repo>}/releases/new?tag=$VERSION
     2. Set release title: $VERSION
     3. Paste these notes:

----- copy below -----
$NOTES
----- copy above -----

     4. Drag-and-drop these files into the asset uploader:
EOF
    ls "$DIST"/*.tar.gz "$DIST"/*.zip "$DIST"/SHA256SUMS
    echo
    echo "   Then click 'Publish release'."
fi
