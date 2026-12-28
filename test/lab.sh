#!/bin/bash
# Checks a build on four real hosts, which are Incus containers with their own Incus inside:
#   a          public address 203.0.113.10
#   b and c    behind the router n1, which does not send packets for its public address back inside
#   d          behind another router, n2
# Starts from the previous release, so it covers the upgrade as well. Run it with "make lab".
#
# Needs root, Incus, btrfs-progs, python3, 6 GB of memory, 15 GB of disk and access to the internet. It touches only
# instances and a storage pool named hw-lab*, and networks named hwlab-*. The base container stays, so the next run is faster.
#   KEEP=1    leave the hosts running; look around with: incus exec hw-lab-a -- hostweave status
#   FROM=N    the release to upgrade from, the latest one by default
set -uo pipefail
exec </dev/null
cd "$(dirname "$0")" # with hostweave-linux-amd64 and install.sh beside
repo=https://github.com/szymongalka/hostweave
from=${from:-${FROM:-$(curl -fsSLI -o /dev/null -w '%{url_effective}' $repo/releases/latest | sed 's|.*/||')}}
base=hw-lab-base
logs=${logs:-$(mktemp -d /tmp/hw-lab.XXXXXX)}
failed=0 count=0 began=$SECONDS

on() { # on HOST COMMAND: runs it as root on the host
	incus exec "hw-lab-$1" -- bash -c "set -o pipefail; $2" </dev/null
}

check() { # check TITLE FUNCTION: one line of output, the details only when it fails
	local start=$SECONDS log
	count=$((count + 1))
	log=$logs/$count.log
	# In another process, because Bash ignores "set -e" in everything called from a condition.
	if logs=$logs from=$from bash ./lab.sh "$2" >"$log" 2>&1; then
		printf 'ok    %3d s  %s\n' $((SECONDS - start)) "$1"
		return 0
	fi
	failed=$((failed + 1))
	printf 'FAIL  %3d s  %s\n' $((SECONDS - start)) "$1"
	tail -n 25 "$log" | sed 's/^/      | /'
	return 1
}

within() { # within SECONDS COMMAND...: repeats the command until it succeeds
	local end=$((SECONDS + $1))
	shift
	until "$@"; do
		[ $SECONDS -lt $end ] || { echo "gave up: $*"; return 1; }
		sleep 1
	done
}

each() { # each COMMAND: on all hosts at once, or on those listed in $hosts
	local pids=() bad=0 h
	for h in ${hosts:-a b c d}; do on $h "$1" & pids+=($!); done
	for h in "${pids[@]}"; do wait "$h" || bad=1; done
	return $bad
}

path() { on "$1" "hostweave status" | awk -v h="$2" '$1 == h { print $3 }'; } # direct, via, unreachable or this
path_is() { [ "$(path "$1" "$2")" = "$3" ]; }
address() { on a "hostweave status --json" | python3 -c '
import json, sys
print(*[n["IP"] for s in json.load(sys.stdin)["Status"].values() for i in s["Instances"] or [] if i["Name"] == sys.argv[1] for n in i["Nics"]])' "$1"; }
has_address() { [ -n "$(address "$1")" ]; }
pings() { on "$1" "incus exec $2 -- ping -c 3 -i 0.3 -W 2 -s 1200 -q $3" | grep ' 0% packet loss'; }
runs_on() { [ "$(on "$1" "incus list -f csv -c s '^$2\$'")" = RUNNING ]; }

watch_ping() { on "$1" "incus exec $2 -- ping -i 0.2 -w $4 -q $3" >"$logs/ping" 2>&1 & watched=$!; sleep 1; }
end_ping() { # sets $lost to the number of lost pings; not a function to call in $(), because only this shell can wait
	wait $watched || true
	cat "$logs/ping"
	lost=$(awk '/packets transmitted/ { print $1 - $4 }' "$logs/ping")
}

clean() {
	for h in a b c d n1 n2; do incus delete -f hw-lab-$h 2>/dev/null; done
	return 0
}

networks() {
	local n
	incus network show hwlab-wan >/dev/null 2>&1 || incus network create hwlab-wan ipv4.address=203.0.113.1/24 ipv4.nat=true ipv6.address=none
	for n in hwlab-lan1 hwlab-lan2; do
		incus network show $n >/dev/null 2>&1 || incus network create $n ipv4.address=none ipv6.address=none
	done
	modprobe -a wireguard ip_gre
	incus storage show hw-lab >/dev/null 2>&1 || incus storage create hw-lab btrfs size=15GiB # copies take no space
}

boot() { # boot NAME
	incus start "hw-lab-$1"
	within 60 on "$1" "systemctl is-active -q multi-user.target"
}

make_base() {
	networks
	[ "$(incus config get $base user.release 2>/dev/null)" != "$from" ] || return 0
	incus delete -f $base 2>/dev/null || true
	incus launch images:debian/13 $base -s hw-lab -n hwlab-wan -c security.nesting=true
	incus exec $base -- sh -ec "
		until getent hosts deb.debian.org; do sleep 1; done
		apt-get update -qq; DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl sudo iputils-ping
		grep -q ^root: /etc/subuid || echo root:1000000:1000000 | tee -a /etc/subuid >>/etc/subgid
		echo force-unsafe-io >/etc/dpkg/dpkg.cfg.d/lab # much faster
		curl -fsSL $repo/releases/download/$from/install.sh | sh -s -- version
		systemctl stop incus.socket incus.service
		apt-get clean
		rm -rf /var/lib/incus/* # every host needs its own certificate
		: >/etc/machine-id"
	if grep -q ^ID=ubuntu /etc/os-release; then # its newer AppArmor misreads the rules from Debian inside and blocks everything
		incus exec $base -- sh -ec "mkdir -p /etc/systemd/system/incus.service.d
			printf '[Service]\nEnvironment=INCUS_SECURITY_APPARMOR=false\n' >/etc/systemd/system/incus.service.d/lab.conf"
	fi
	incus stop $base
	incus config set $base user.release="$from"
}

machine() { # machine NAME NETWORK ADDRESS GATEWAY
	incus copy $base "hw-lab-$1"
	incus config device set "hw-lab-$1" eth0 network="$2" >/dev/null
	printf '[Match]\nName=eth0\n[Network]\nAddress=%s/24\nGateway=%s\nDNS=203.0.113.1\n' "$3" "$4" | incus file push -q - "hw-lab-$1/etc/systemd/network/eth0.network"
}

router() { # router NAME ADDRESS NETWORK INSIDE; like at home, it drops what nobody inside asked for
	machine "$1" hwlab-wan "$2" 203.0.113.1
	incus config device add "hw-lab-$1" eth1 nic network="$3" name=eth1
	printf '[Match]\nName=eth1\n[Network]\nAddress=%s/24\n' "$4" | incus file push -q - "hw-lab-$1/etc/systemd/network/eth1.network"
	boot "$1"
	on "$1" "systemctl disable -q --now incus.socket incus.service; sysctl -q net.ipv4.ip_forward=1
		nft 'table ip nat { chain out { type nat hook postrouting priority srcnat; oifname eth0 masquerade; }; }
			table ip fw { chain in { type filter hook input priority filter; iifname eth0 ct state new drop; }; }'"
}

start_hosts() {
	local h
	router n1 203.0.113.21 hwlab-lan1 192.168.77.1
	router n2 203.0.113.22 hwlab-lan2 192.168.88.1
	machine a hwlab-wan 203.0.113.10 203.0.113.1
	machine b hwlab-lan1 192.168.77.11 192.168.77.1
	machine c hwlab-lan1 192.168.77.12 192.168.77.1
	machine d hwlab-lan2 192.168.88.11 192.168.88.1
	for h in a b c d; do
		boot $h
		on $h "mkdir -p /root/new"
		incus file push -q hostweave-linux-amd64 install.sh hw-lab-$h/root/new/
	done
	each 'until getent hosts github.com && incus info; do sleep 1; done >/dev/null 2>&1'
}

pool='incus storage create default dir && incus profile device add default root disk path=/ pool=default'

join() { # join HOST: runs the command printed by an invite
	local cmd
	cmd=$(on a "hostweave invite 2>&1" | grep '| sudo sh')
	on "$1" "$cmd --name $1"
}

old_network() {
	on a "curl -fsSL $repo/releases/download/$from/install.sh | sh -s -- init --name a --endpoint 203.0.113.10; $pool"
	join b
	on b "$pool"
	within 60 path_is a b direct
	on a "hostweave version" | grep -F "$from"
}

first_instances() {
	on a "incus launch images:alpine/3.22 i-a" & on b "incus launch images:alpine/3.22 i-b"
	wait
	within 40 has_address i-a
	within 40 has_address i-b
	within 20 pings a i-a "$(address i-b)"
}

upgrade() { # one host at a time, so for a while the versions are mixed
	watch_ping a i-a "$(address i-b)" 40
	on a "sh /root/new/install.sh upgrade"
	sleep 8
	path_is b a direct
	on b "sh /root/new/install.sh upgrade"
	end_ping
	[ "$lost" = 0 ]
	[ "$(on a 'hostweave version')" = "$(on b 'hostweave version')" ]
	on a "hostweave version" | grep -vF "$from "
}

go_back() { # the previous version must cope with what the new one saved
	on b "curl -fsSL $repo/releases/download/$from/install.sh | sh -s -- upgrade"
	on b "hostweave version" | grep -F "$from "
	within 30 path_is b a direct
	within 20 pings a i-a "$(address i-b)"
	on b "sh /root/new/install.sh upgrade"
	within 30 path_is b a direct
	[ "$(on a 'hostweave version')" = "$(on b 'hostweave version')" ]
}

join_new() {
	join c
	join d
	hosts="c d" each "$pool; incus launch images:alpine/3.22 i-\$(hostweave status | awk '\$3 == \"this\" { print \$1 }')"
	within 60 has_address i-c
	within 60 has_address i-d
}

same_nat() { # without the local addresses b and c would only reach each other through a
	within 60 path_is b c direct
	within 30 path_is c b direct
	on b "wg show wg0 endpoints" | grep 192.168.77.12:51820
}

two_nats() { # both sides learn the address of the other one from a, and open the way by sending at the same time
	within 60 path_is b d direct
	within 30 path_is d c direct
	on b "wg show wg0 endpoints" | grep 203.0.113.22:
}

nat_moves() { # the provider gives d another address
	local start=$SECONDS
	on n2 "ip addr add 203.0.113.32/24 dev eth0; ip addr del 203.0.113.22/24 dev eth0; ip route replace default via 203.0.113.1"
	within 20 pings b i-b "$(address i-d)" # at first through a
	within 60 on b "wg show wg0 endpoints | grep 203.0.113.32:"
	within 30 path_is b d direct
	within 30 path_is c d direct
	echo "direct after $((SECONDS - start)) s"
}

domain_moves() { # a is known by a name, and its address changes
	local start h
	hosts="a b c d" each "echo 203.0.113.10 a.example.com >>/etc/hosts"
	on a "hostweave endpoint a.example.com | grep 'now a.example.com:51820'"
	within 20 on d "hostweave status --json | grep -q a.example.com:51820"
	start=$SECONDS
	on a "ip addr add 203.0.113.11/24 dev eth0; ip addr del 203.0.113.10/24 dev eth0; ip route replace default via 203.0.113.1
		sed -i 's/Address=.*/Address=203.0.113.11\/24/' /etc/systemd/network/eth0.network"
	each "sed -i 's/^203.0.113.10 /203.0.113.11 /' /etc/hosts" # /etc/hosts plays the DNS server
	for h in b c d; do within 90 on $h "wg show wg0 endpoints | grep 203.0.113.11:"; done
	within 40 pings d i-d "$(address i-a)"
	for h in b c d; do within 30 path_is $h a direct; done
	echo "back after $((SECONDS - start)) s"
}

everyone() {
	local i h t
	for i in a b c d; do
		for t in 100.64.0.1 100.64.0.2 100.64.0.3 100.64.0.4 $(address i-a) $(address i-b) $(address i-c) $(address i-d); do within 15 pings $i i-$i "$t"; done
	done
}

new_instances() { # each must get exactly the address that other hosts see, and its first start must not be blocked
	each 'for i in 1 2 3 4; do incus launch images:alpine/3.22 n$i-$(hostname) || exit 1; done
		for i in 5 6 7 8; do incus create images:alpine/3.22 n$i-$(hostname) && sleep 0.$i && incus start n$i-$(hostname) || exit 1; done
		sleep 14
		for i in 1 2 3 4 5 6 7 8; do
			pin=$(incus config device get n$i-$(hostname) eth0 ipv4.address)
			has=$(incus list -f csv -c 4 "^n$i-$(hostname)\$" | cut -d" " -f1)
			echo "n$i pinned $pin has $has"
			[ -n "$pin" ] && [ "$pin" = "$has" ] || bad=1
		done
		incus delete -f $(incus list -f csv -c n "^n[1-8]-")
		[ -z "${bad:-}" ]'
}

oci() {
	on b "incus remote add oci https://mirror.gcr.io --protocol=oci && incus launch oci:library/nginx:alpine web"
	within 40 has_address web
	within 20 on c "curl -fsS -m 3 -o /dev/null http://$(address web)/"
	on b "incus delete -f web"
}

moves() {
	local ip
	on b "incus launch images:alpine/3.22 m && sleep 6 && incus exec m -- sh -c 'echo kept >/root/data'"
	within 30 has_address m
	ip=$(address m)
	on b "hostweave move m c"
	within 20 pings a i-a "$ip"
	on c "hostweave move m a"
	within 20 pings b i-b "$ip"
	on a "hostweave move m b"
	within 20 pings c i-c "$ip"
	[ "$(on b 'incus exec m -- cat /root/data')" = kept ]
	on b "incus delete -f m && incus create images:alpine/3.22 fresh && sleep 5 && hostweave move fresh a"
	on a "incus start fresh"
	within 40 has_address fresh
	within 20 pings b i-b "$(address fresh)"
	on a "incus delete -f fresh"
}

view() { # all hosts in one Incus web UI
	on a 'cd /root && openssl req -x509 -newkey rsa:2048 -nodes -keyout k.pem -out c.pem -days 2 -subj /CN=lab 2>/dev/null
		hostweave cert add lab --file c.pem && hostweave web on'
	within 40 members 4
	on a "curl -fsSk --cert /root/c.pem --key /root/k.pem https://100.64.0.1:7443/1.0/instances" | python3 -c '
import json, sys
found = [u.split("/")[-1].split("?")[0] for u in json.load(sys.stdin)["metadata"]]
assert {"i-a", "i-b", "i-c", "i-d"} <= set(found), found'
}
members() {
	on a "curl -fsSk --cert /root/c.pem --key /root/k.pem 'https://100.64.0.1:7443/1.0/cluster/members?recursion=1'" |
		python3 -c 'import json, sys; m = json.load(sys.stdin)["metadata"]; sys.exit(sum(x["status"] == "Online" for x in m) != int(sys.argv[1]))' "$1"
}

agent_killed() {
	watch_ping a i-a "$(address i-b)" 12
	on b "systemctl kill -s KILL hostweave"
	end_ping
	[ "$lost" = 0 ]
	within 20 on b "systemctl is-active hostweave"
}

bird_killed() {
	watch_ping a i-a "$(address i-b)" 25
	on b "systemctl kill -s KILL bird"
	end_ping
	[ "$lost" -lt 75 ] # 15 s
	pings a i-a "$(address i-b)"
}

public_down() { # the hosts behind NAT must not depend on the only public host
	local ip far
	ip=$(address i-c) far=$(address i-d)
	watch_ping b i-b "$ip" 45
	trap 'incus start hw-lab-a 2>/dev/null || true' EXIT # the next checks need it also after a failure
	incus stop -f hw-lab-a
	pings c i-c "$far"
	end_ping
	[ "$lost" = 0 ]
	pings c i-c "$far"
	path_is b a unreachable
	boot a
	within 90 path_is b a direct
	within 60 runs_on a i-a # Incus starts it again by itself
	within 40 pings b i-b "$(address i-a)"
}

detour() { # no direct way between b and c
	local ip
	ip=$(address i-c)
	on c "printf 'table inet lab { chain i { type filter hook input priority -300; ip saddr 192.168.77.11 drop; }; }' >/root/cut.nft && nft -f /root/cut.nft"
	within 40 path_is b c via
	within 20 pings b i-b "$ip"
	on c "nft delete table inet lab"
	within 60 path_is b c direct
	within 20 pings b i-b "$ip"
}

rejoin() {
	on a "hostweave remove c"
	on c "incus config trust list -f csv | grep hostweave-h" # from the moves before
	on c "incus delete -f i-c; hostweave leave"
	on c "! incus config trust list -f csv | grep hostweave-"
	join c
	within 90 path_is b c direct
	on b "incus launch images:alpine/3.22 back"
	within 40 has_address back
	on b "hostweave move back c"
	within 20 pings a i-a "$(address back)"
}

quiet() { # no errors left behind
	local h
	each 'hostweave status >/dev/null'
	for h in a b c d; do
		on $h "hostweave status" | tee /dev/stderr | grep '^!' && return 1
		on $h "journalctl -u hostweave --no-pager" | grep -E 'panic|fatal error|DATA RACE' && return 1
	done
	return 0
}

if [ $# -gt 0 ]; then # one check, see above
	set -ex
	"$1"
	exit
fi
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
echo "Upgrade from $from to $(./hostweave-linux-amd64 version). Logs: $logs"
clean
# Nothing below makes sense without these.
check "base container with $from" make_base &&
	check "four hosts start" start_hosts &&
	check "network of a and b on $from" old_network &&
	check "instances reach each other" first_instances &&
	check "upgrade host by host without losing a packet" upgrade &&
	check "back to $from and forward again" go_back &&
	check "c and d join with the new version" join_new && {
	check "hosts behind the same NAT connect directly" same_nat
	check "hosts behind different NATs connect directly" two_nats
	check "every instance reaches every host and instance" everyone
	check "32 new instances have the address other hosts see" new_instances
	check "OCI container answers from another host" oci
	check "moves keep the address and data" moves
	check "all hosts in one web UI" view
	check "agent killed: no packet lost" agent_killed
	check "BIRD killed: back within 15 s" bird_killed
	check "public host down: the others stay connected" public_down
	check "no direct way: traffic goes through another host" detour
	check "address of a NAT changes: direct again" nat_moves
	check "public host under a name changes its address" domain_moves
	check "a host leaves, returns and takes an instance" rejoin
	check "no errors left" quiet
}
if [ $failed -gt 0 ]; then
	for h in a b c d; do on $h "hostweave status; wg show wg0; journalctl -u hostweave -n 200 --no-pager; tail -n 20 /var/log/incus/*/lxc.log" >"$logs/host-$h.log" 2>&1; done
	echo "FAILED: $failed of $count in $((SECONDS - began)) s. Logs: $logs"
else
	echo "All $count checks passed in $((SECONDS - began)) s."
	rm -r "$logs"
fi
[ -n "${KEEP:-}" ] || clean
[ $failed = 0 ]
