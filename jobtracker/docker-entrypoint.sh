#!/bin/bash
set -euo pipefail
umask 077
export DATA_DIR="${DATA_DIR:-/app/data}"
export SALARYSLEUTH_BIN="${SALARYSLEUTH_BIN:-/app/salarysleuth}"
mkdir -p "$DATA_DIR"
cd /app
# Run the tracker and scraper as the data folder's owner, or as an unused ID if
# that is root. Backup and restore stay root so they can use any mounted folder.
as_user=()
give_data_to_user() { :; }
if [[ "$(id -u)" == 0 ]]; then
    uid="$(stat -c %u "$DATA_DIR")" gid="$(stat -c %g "$DATA_DIR")"
    if [[ "$uid" == 0 ]]; then uid=10001 gid=10001; fi
    as_user=(setpriv --reuid "$uid" --regid "$gid" --clear-groups --no-new-privs env HOME=/tmp)
    give_data_to_user() {
        # A running tracker may replace a file meanwhile, so try twice.
        local files=(find "$DATA_DIR" -ignore_readdir_race -xdev ! -uid "$uid" -exec chown -h "$uid:$gid" {} +)
        "${files[@]}" 2>/dev/null || "${files[@]}"
    }
fi
# With NETWORK_GUARD=on and the NET_ADMIN capability, keep the container off private
# networks, so that a break-in can't spread to its neighbours. The rules are set as
# root and the tracker's user can't change them. NETWORK_GUARD_ALLOW lists private
# "address:port" pairs it still needs; NETWORK_GUARD_FROM, who may connect to it.
guard_network() {
    [[ "${NETWORK_GUARD:-}" == on ]] || return 0
    local item allow="" from="" ip='([0-9]{1,3}\.){3}[0-9]{1,3}'
    for item in ${NETWORK_GUARD_ALLOW:-}; do
        [[ "$item" =~ ^$ip:[0-9]{1,5}$ ]] || { echo "NETWORK_GUARD_ALLOW: $item is not address:port" >&2; exit 2; }
        allow+="ip daddr ${item%:*} tcp dport ${item#*:} accept; "
    done
    for item in ${NETWORK_GUARD_FROM:-}; do
        [[ "$item" =~ ^$ip(/[0-9]{1,2})?$ ]] || { echo "NETWORK_GUARD_FROM: $item is not an address" >&2; exit 2; }
        from+="ip saddr $item accept; "
    done
    if [[ -n "$from" ]]; then from+="drop"; else from="accept"; fi
    nft -f - <<< "
        table inet guard
        delete table inet guard
        table inet guard {
            chain out {
                type filter hook output priority 0; policy accept;
                oif lo accept
                ct state established,related accept
                icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit } accept
                $allow
                ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.0.0.0/24, 192.168.0.0/16, 198.18.0.0/15, 224.0.0.0/3 } reject
                ip6 daddr { ::/127, ::ffff:0:0/96, 64:ff9b::/96, fc00::/7, fe80::/10, ff00::/8 } reject
            }
            chain in {
                type filter hook input priority 0; policy accept;
                iif lo accept
                ct state established,related accept
                icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-advert } accept
                $from
            }
        }" || { echo "NETWORK_GUARD=on, but the rules could not be set. Add the NET_ADMIN capability." >&2; exit 2; }
}
prepare() {
    guard_network
    give_data_to_user
    if ! "${as_user[@]}" test -w "$DATA_DIR"; then echo "User ID ${uid:-$(id -u)} cannot write to $DATA_DIR" >&2; exit 2; fi
    if ! "${as_user[@]}" test -r /app/config.yaml; then echo "User ID ${uid:-$(id -u)} cannot read config.yaml. Run chmod 644 config.yaml on the host." >&2; exit 2; fi
}
run_scraper() {
    # An empty description means the tracker's default searches.
    "${as_user[@]}" /app/jobtracker -scrape -pages "${SCRAPE_PAGES:-20}" -description "${SCRAPE_DESCRIPTION:-}"
}
start_web() {
    exec "${as_user[@]}" /app/jobtracker -web -port "${WEB_PORT:-9090}"
}
case "${1:-web}" in
    scrape) prepare; run_scraper ;;
    lists) prepare; "${as_user[@]}" /app/jobtracker -lists ;;
    web) prepare; start_web ;;
    scrape-and-web) prepare; run_scraper; start_web ;;
    backup|check-backup|restore)
        if [[ $# -ne 2 ]]; then echo "Usage: $1 PATH" >&2; exit 2; fi
        # A folder that isn't mounted disappears with the container.
        if [[ "$1" == backup ]] && [[ ! -d "$2" || "$(df --output=target "$2" | tail -1)" == / ]]; then
            echo "$2 is not an existing mounted folder. Add -v /your/folder:$2 to docker compose run." >&2; exit 2
        fi
        status=0
        /app/jobtracker "-$1" "$2" || status=$?
        if ! give_data_to_user; then
            echo "Could not hand $DATA_DIR to user ID $uid" >&2
            if [[ "$1" == restore ]]; then status=1; fi
        fi
        exit "$status" ;;
    *) echo "Usage: [web|scrape|lists|scrape-and-web|backup FOLDER|check-backup FILE|restore FILE]" >&2; exit 2 ;;
esac
