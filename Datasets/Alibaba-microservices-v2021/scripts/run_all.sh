#!/usr/bin/env bash
# Fetch, verify and aggregate the Alibaba microservices-v2021 MSRTQps trace.
#
# Sizes come from the Content-Length of each object on the OSS endpoint, taken
# before the download started. Verifying against them catches a transfer cut
# short by a dropped connection, which wget -c would otherwise leave in place
# as a short but plausible-looking file.
set -uo pipefail

S=$(dirname "$0")
raw=/home/achintha-ekanayake/github_projects/lit-review/Datasets/Alibaba-microservices-v2021/raw
agg=/home/achintha-ekanayake/github_projects/lit-review/Datasets/Alibaba-microservices-v2021/aggregated

expected() {
    case $1 in
        0) echo 846329272;;  1) echo 845625495;;  2) echo 839953804;;
        3) echo 847128080;;  4) echo 857758385;;  5) echo 840913709;;
        6) echo 849615727;;  7) echo 839031809;;  8) echo 864247757;;
        9) echo 834195441;; 10) echo 846207790;; 11) echo 853120467;;
       12) echo 865286060;; 13) echo 853247581;; 14) echo 835213365;;
       15) echo 834852006;; 16) echo 833377991;; 17) echo 834294930;;
       18) echo 859331166;; 19) echo 839047424;; 20) echo 830852202;;
       21) echo 840313423;; 22) echo 829247592;; 23) echo 830623829;;
       24) echo 33448741;;
    esac
}

# Retry the whole fetch: a connection dropped mid-file leaves a partial that the
# next pass resumes, so repeated passes converge even on an unreliable link.
for pass in 1 2 3 4 5 6 7 8 9 10; do
    missing=0
    for i in $(seq 0 24); do
        f="$raw/MSRTQps_$i.tar.gz"
        have=$( [ -f "$f" ] && stat -c%s "$f" || echo 0 )
        [ "$have" -eq "$(expected "$i")" ] || missing=$((missing + 1))
    done
    echo "=== pass $pass: $missing of 25 archives incomplete"
    [ "$missing" -eq 0 ] && break
    bash "$S/fetch_parallel.sh" "$S/msrtqps_urls.txt" "$raw" 6
done

echo "=== verifying sizes"
bad=0
for i in $(seq 0 24); do
    f="$raw/MSRTQps_$i.tar.gz"
    have=$( [ -f "$f" ] && stat -c%s "$f" || echo 0 )
    want=$(expected "$i")
    if [ "$have" -ne "$want" ]; then
        echo "  MSRTQps_$i: $have != $want"
        bad=$((bad + 1))
    fi
done
echo "=== $((25 - bad)) of 25 archives complete"

echo "=== aggregating"
bash "$S/aggregate_msrtqps.sh" "$raw" "$agg"

echo "=== combining"
head -0 /dev/null > "$agg/msrtqps_by_service.csv"
echo "timestamp,msname,metric,sum_value,instance_count" > "$agg/msrtqps_by_service.csv"
for i in $(seq 0 24); do
    [ -s "$agg/agg_$i.csv" ] && cat "$agg/agg_$i.csv" >> "$agg/msrtqps_by_service.csv"
done
echo "=== combined rows: $(( $(wc -l < "$agg/msrtqps_by_service.csv") - 1 ))"
echo "=== DONE"
