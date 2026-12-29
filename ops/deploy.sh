#!/usr/bin/env bash
# Ship HEAD to the mnemonic server: build here for the server's CPU, keep the
# running binary as mnemonic.prev, install, restart. The ssh user is root or
# has passwordless sudo.
# Roll back: sudo mv /usr/local/bin/mnemonic.prev /usr/local/bin/mnemonic && sudo systemctl restart mnemonic
set -euo pipefail
HOST=${MNEMONIC_DEPLOY_HOST:?set MNEMONIC_DEPLOY_HOST to the ssh target, e.g. root@your-server}
case "$(ssh "$HOST" uname -m)" in
	x86_64) arch=amd64 ;;
	aarch64) arch=arm64 ;;
	*) echo "deploy.sh: no build for the server's CPU" >&2; exit 1 ;;
esac
out=$(mktemp -d)
trap 'rm -f "$out/mnemonic" "$out/src.tgz"; rmdir "$out"' EXIT
if [[ -n "$(git status --porcelain)" ]]; then
	echo "deploy.sh: commit first; it ships HEAD" >&2
	exit 1
fi
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags server -ldflags "-X main.commit=$(git rev-parse --short HEAD)" -o "$out/mnemonic" ./cmd/mnemonic
git archive --format=tar.gz -o "$out/src.tgz" HEAD ops
stage=$(ssh "$HOST" mktemp -d)
scp -q "$out/mnemonic" "$out/src.tgz" "$HOST:$stage/"
ssh "$HOST" "set -e
cd '$stage' && tar -xzf src.tgz
[ ! -f /usr/local/bin/mnemonic ] || sudo cp -p /usr/local/bin/mnemonic /usr/local/bin/mnemonic.prev
sudo bash ops/install-server.sh ./mnemonic >/dev/null
sudo systemctl restart mnemonic
systemctl show mnemonic -p MainPID -p ActiveState
/usr/local/bin/mnemonic version"
