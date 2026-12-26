#!/bin/sh
# Installs Hostweave on Debian 13 and passes the arguments to the program:
#   curl -fsSL URL/install.sh | sudo sh    # guided setup of the first host
#   curl -fsSL URL/install.sh | sudo sh -s -- init --name waw --endpoint 203.0.113.5
# "make release" fills in the address and checksum of the matching program.
set -eu
umask 022

url='@URL@'
sha256='@SHA256@'
root=/opt/hostweave

fail() {
	echo "Error: $*" >&2
	exit 1
}

install_packages() {
	export DEBIAN_FRONTEND=noninteractive
	[ -z "$(dpkg --audit)" ] || dpkg --configure -a # finish an interrupted installation
	packages=
	command -v bird >/dev/null || packages="$packages bird2"
	command -v wg >/dev/null || packages="$packages wireguard-tools"
	command -v nft >/dev/null || packages="$packages nftables"
	command -v incus >/dev/null || packages="$packages incus incus-ui-canonical"
	[ -n "$packages" ] || return 0

	# shellcheck source=/dev/null
	. /etc/os-release
	[ "${ID:-}" = debian ] && [ "${VERSION_ID:-}" = 13 ] || fail "Debian 13 is required"
	case $packages in *incus*)
		mkdir -p /etc/apt/keyrings
		curl -fsSL https://pkgs.zabbly.com/key.asc -o /etc/apt/keyrings/zabbly.asc
		cat >/etc/apt/sources.list.d/zabbly-incus-stable.sources <<-EOF
			Enabled: yes
			Types: deb
			URIs: https://pkgs.zabbly.com/incus/stable
			Suites: $VERSION_CODENAME
			Components: main
			Architectures: amd64
			Signed-By: /etc/apt/keyrings/zabbly.asc
		EOF
		;;
	esac
	echo "Installing packages:$packages"
	apt-get update -qq
	# shellcheck disable=SC2086
	apt-get install -y -qq $packages >/dev/null
}

install_program() {
	mkdir -p "$root/bin"
	curl -fsSL "$url/hostweave-linux-amd64" -o "$root/bin/hostweave.new"
	echo "$sha256  $root/bin/hostweave.new" | sha256sum -c --quiet || fail "the downloaded program is damaged"
	chmod 755 "$root/bin/hostweave.new"
	mv "$root/bin/hostweave.new" "$root/bin/hostweave"
}

# In a function, so that a download cut short runs nothing.
main() {
	[ $# -gt 0 ] || set -- setup
	[ "$(id -u)" = 0 ] || fail "run as root"
	[ "$(uname -m)" = x86_64 ] || fail "only x86_64 is supported"
	if [ "$1" != upgrade ] && [ -e "$root/data/local.json" ]; then
		fail "this host is already in a network; the upgrade command installs a new version"
	fi

	install_packages </dev/null
	install_program
	"$root/bin/hostweave" "$@"
	if [ "$1" != upgrade ] && [ -z "$(incus storage list -f csv)" ]; then
		echo "Incus has no storage pool yet. Create one before adding instances."
	fi
}

main "$@"
