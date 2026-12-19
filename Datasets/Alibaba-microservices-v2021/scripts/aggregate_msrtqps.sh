#!/usr/bin/env bash
# Reduce Alibaba microservices-v2021 MSRTQps archives to per-service time series.
#
# Each archive holds one CSV of per-instance samples:
#   ,timestamp,msname,msinstanceid,metric,value
# The CSVs expand to many GiB each, so they are streamed out of the tarball and
# never written to disk. One output file per archive makes the run resumable.
#
# Output rows: timestamp,msname,metric,sum_value,instance_count
#   MCR metrics: sum_value is the total call rate into the service.
#   RT metrics:  sum_value/instance_count is the unweighted mean across instances.
#   instance_count for a *_MCR metric is the number of reporting instances in
#   that bucket, i.e. the service's observed replica count over time.
set -uo pipefail

raw_dir=${1:?usage: aggregate_msrtqps.sh RAW_DIR OUT_DIR}
out_dir=${2:?usage: aggregate_msrtqps.sh RAW_DIR OUT_DIR}
mkdir -p "$out_dir"

for i in $(seq 0 24); do
    archive="$raw_dir/MSRTQps_$i.tar.gz"
    out="$out_dir/agg_$i.csv"
    [ -f "$archive" ] || { echo "skip $i: not downloaded yet"; continue; }
    [ -s "$out" ] && { echo "skip $i: already aggregated"; continue; }
    # An archive written to in the last minute is still downloading.
    if [ -n "$(find "$archive" -mmin -1)" ]; then
        echo "skip $i: still downloading"
        continue
    fi

    # A partially downloaded archive fails the gzip CRC; write to .part and only
    # promote it on success, so a truncated file is never mistaken for a result.
    if tar -xzOf "$archive" "MSRTQps_$i.csv" | awk -F, '
        NR == 1 { next }
        NF < 6 { bad++; next }
        {
            key = $2 "," $3 "," $5
            sum[key] += $6
            cnt[key]++
        }
        END {
            for (k in sum) printf "%s,%.6f,%d\n", k, sum[k], cnt[k]
            if (bad) printf "  (%d malformed rows skipped)\n", bad > "/dev/stderr"
        }' > "$out.part"
    then
        mv "$out.part" "$out"
        echo "done $i: $(wc -l < "$out") rows"
    else
        rm -f "$out.part"
        echo "FAILED $i (incomplete download?)"
    fi
done
