#!/bin/sh
# Build and install meatproxy, with an `mp` alias if none exists.
#
#   curl -fsSL https://raw.githubusercontent.com/jan25/meatproxy/main/install.sh | sh
#   ./install.sh                       # from a local clone
#   MEATPROXY_INSTALL_DIR=~/bin ./install.sh
set -eu

local_src=no
scriptdir=$(CDPATH= cd -- "$(dirname -- "$0")" 2>/dev/null && pwd) || scriptdir=""
if [ -n "$scriptdir" ] && [ -f "$scriptdir/go.mod" ] &&
	grep -q 'module github.com/jan25/meatproxy' "$scriptdir/go.mod"; then
	local_src=yes
	cd "$scriptdir"
fi

if ! command -v go >/dev/null 2>&1; then
	echo "error: go is required (Go 1.26+)" >&2
	exit 1
fi

on_path() {
	printf '%s' "$PATH" | tr ':' '\n' | grep -Fxq "$1"
}

if [ -n "${MEATPROXY_INSTALL_DIR:-}" ]; then
	destdir="$MEATPROXY_INSTALL_DIR"
	mkdir -p "$destdir"
else
	# Prefer a standard system PATH directory, then any writable PATH dir.
	destdir=""
	for candidate in /usr/local/bin /opt/homebrew/bin "$HOME/.local/bin" "$HOME/go/bin"; do
		if [ -d "$candidate" ] && [ -w "$candidate" ] && on_path "$candidate"; then
			destdir="$candidate"
			break
		fi
	done
	if [ -z "$destdir" ]; then
		for candidate in $(printf '%s' "$PATH" | tr ':' '\n'); do
			if [ -d "$candidate" ] && [ -w "$candidate" ]; then
				destdir="$candidate"
				break
			fi
		done
	fi
	if [ -z "$destdir" ]; then
		destdir="$HOME/go/bin"
	fi
	mkdir -p "$destdir"
fi

bin="$destdir/meatproxy"
if [ "$local_src" = yes ]; then
	go build -o "$bin" .
else
	# Piped from a URL (no local source): install the published Go module.
	echo "installing github.com/jan25/meatproxy@latest"
	gobin=$(go env GOBIN)
	[ -n "$gobin" ] || gobin="$(go env GOPATH)/bin"
	# The module proxy can serve a stale @latest; fall back to direct git.
	go install github.com/jan25/meatproxy@latest ||
		GOPROXY=direct go install github.com/jan25/meatproxy@latest
	cp "$gobin/meatproxy" "$bin"
fi
echo "installed: $bin"

# Refresh the standard Go bin too, so old installs on PATH get the new binary.
gobin="$HOME/go/bin/meatproxy"
if [ "$gobin" != "$bin" ] && [ -d "$(dirname "$gobin")" ]; then
	cp "$bin" "$gobin"
	echo "refreshed: $gobin"
fi

# `mp` works immediately in any shell, even before rc files are sourced.
ln -sf "$bin" "$destdir/mp"
echo "linked: $destdir/mp -> meatproxy"
if [ "$gobin" != "$bin" ] && [ -d "$(dirname "$gobin")" ]; then
	ln -sf "$gobin" "$(dirname "$gobin")/mp"
fi
if ! on_path "$destdir"; then
	echo "add $destdir to your PATH to use 'meatproxy' directly"
fi

# Add an alias too, unless one already exists in any common shell config.
fishrc="$HOME/.config/fish/config.fish"
found=no
for f in "$HOME/.zshrc" "$HOME/.bashrc" "$HOME/.bash_profile" "$HOME/.profile" "$fishrc"; do
	if [ -f "$f" ] && grep -Eq '^[[:space:]]*alias[[:space:]]+mp=' "$f"; then
		found=yes
		break
	fi
done
if [ "$found" = no ]; then
	case "$(basename "${SHELL:-/bin/sh}")" in
		zsh) rc="$HOME/.zshrc" ;;
		bash) rc="$HOME/.bashrc" ;;
		fish) rc="$fishrc" ;;
		*) rc="$HOME/.profile" ;;
	esac
	mkdir -p "$(dirname "$rc")"
	touch "$rc"
	printf '\n# meatproxy\nalias mp='"'"'meatproxy'"'"'\n' >> "$rc"
	echo "added alias mp=meatproxy to $rc (restart your shell or run: source $rc)"
fi
