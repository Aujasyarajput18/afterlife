#!/bin/sh
# Rescues three gadgets on a real network: every company, every gadget, the
# internet and Afterlife have a container and an address of their own. Nothing
# is downloaded, nothing can be reached from outside, and nothing is left
# behind. It takes about ten minutes, because everything happens in real time.
#
#   sh test/house/run.sh          the whole play
#   sh test/house/run.sh check    only "afterlife check", in different situations
set -eu
cd "$(dirname "$0")/../.."
name=afterlife-test
key=only-for-this-test
inside=192.168.77
outside=203.0.113
work=$(mktemp -d)

clean() {
	ids=$(docker ps -aq --filter "label=$name")
	[ -z "$ids" ] || docker rm -f $ids >/dev/null
	for n in home internet; do docker network rm $name-$n >/dev/null 2>&1 || true; done
	docker rmi $name >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap clean EXIT
trap 'exit 1' INT TERM

echo "Building…"
arch=$(docker version -f '{{.Server.Arch}}')
for p in ./cmd/afterlife ./test/house; do
	CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -o "$work/" $p
done
printf 'FROM scratch\nCOPY afterlife house /\nLABEL %s=image\n' $name >"$work/Dockerfile"
docker build -q -t $name "$work" >/dev/null
docker network create --internal --label $name --subnet $inside.0/24 $name-home >/dev/null
docker network create --internal --label $name --subnet $outside.0/24 $name-internet >/dev/null

# start NAME NETWORK ADDRESS COMMAND… runs a part in the background.
start() {
	who=$1 net=$2 ip=$3
	shift 3
	docker run -d --label $name --name "$name-$who" --network "$name-$net" --ip "$ip" -e AFTERLIFE_KEY=$key $name "$@" >/dev/null
}

start net internet $outside.53 /house internet Plonk=$outside.11 Glowbert=$outside.12 Lumpkin=$outside.13

# "afterlife check" on a computer with two network cards.
check() {
	docker rm -f $name-check >/dev/null 2>&1 || true
	docker create --label $name --name $name-check --network $name-home "$@" $name /afterlife check --dns $outside.53 >/dev/null
	docker network connect $name-internet $name-check
	docker start -a $name-check 2>&1 || true
}
expect() {
	case "$2" in
	*"$1"*) ;;
	*) echo "\"$1\" is missing in:"; echo "$2"; exit 1 ;;
	esac
}
said=$(check)
expect "This computer is $inside." "$said"
expect "This computer is ready" "$said"
said=$(check --user 1000 --sysctl net.ipv4.ip_unprivileged_port_start=1024)
expect "This user may not open port 53 (DNS)" "$said"
expect "setcap cap_net_bind_service=+ep /afterlife" "$said"
echo "\"afterlife check\" tells a computer that is ready from one that is not"
[ "${1:-}" != check ] || exit 0

n=1
for brand in Plonk Glowbert Lumpkin; do
	start "$brand-company" internet $outside.1$n /house company $brand $outside.1$n
	docker network connect --ip $inside.1$n $name-home "$name-$brand-company" # for the app
	n=$((n + 1))
done
docker network connect --ip $inside.53 $name-home $name-net
docker create --label $name --name $name-computer --network $name-home --ip $inside.2 -e AFTERLIFE_KEY=$key \
	--cap-drop ALL --cap-add NET_BIND_SERVICE --sysctl net.ipv4.ip_unprivileged_port_start=1024 \
	$name /afterlife run --at :5252 --data /data --dns $outside.53 >/dev/null
docker network connect --ip $outside.2 $name-internet $name-computer
docker start $name-computer >/dev/null
n=1
for brand in Plonk Glowbert Lumpkin; do
	start "$brand-gadget" home $inside.2$n /house gadget $brand $inside.2
	docker network connect $name-internet "$name-$brand-gadget" # what the router does in a real home
	n=$((n + 1))
done

family() {
	docker run --rm --label $name --name $name-family --network $name-home -e AFTERLIFE_KEY=$key $name /house family $inside.2:5252 "$1" \
		Plonk,$inside.21,$inside.11,goodbye,gone,$inside.53 \
		Glowbert,$inside.22,$inside.12,vanish,returns,$inside.53 \
		Lumpkin,$inside.23,$inside.13,refuse,gone,$inside.53 || {
		echo "--- what Afterlife said:"
		docker logs $name-computer 2>&1 | tail -40
		exit 1
	}
}
family first
echo "The power fails, and comes back."
docker kill $name-computer >/dev/null
docker start $name-computer >/dev/null
family second
echo "--- what Afterlife said:"
docker logs $name-computer 2>&1
echo "Everybody is happy."
