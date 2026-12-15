#!/usr/bin/env bash
set -euo pipefail
version=8.30.1
sha256=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb
cd "$RUNNER_TEMP"
curl -fsSLo gitleaks.tgz "https://github.com/gitleaks/gitleaks/releases/download/v${version}/gitleaks_${version}_linux_x64.tar.gz"
echo "$sha256  gitleaks.tgz" | sha256sum -c -
tar -xzf gitleaks.tgz gitleaks
sudo install gitleaks /usr/local/bin/gitleaks
