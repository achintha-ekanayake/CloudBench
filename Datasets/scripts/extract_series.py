"""Decode WorldCup98 and ClarkNet into dense per-second / per-minute demand series.

WorldCup98 records are a fixed 20-byte big-endian struct (ita_public_tools/src/request.h):
four uint32 -- timestamp, clientID, objectID, size -- then four uint8 -- method, status,
type, server. Only the leading timestamp is needed for a demand series.

ClarkNet is plain Common Log Format; only the bracketed timestamp is needed.

Output is dense: every bucket in the span is present and gaps are written as real zeros,
so a reader never has to guess whether a missing row means no traffic or no record.
"""
import calendar
import glob
import gzip
import os
import re
import sys
from multiprocessing import Pool

import numpy as np

SRC, DST = sys.argv[1], sys.argv[2]
REC = 20
CHUNK = REC * 1024 * 1024

MON = {m: i + 1 for i, m in enumerate(
    "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec".split())}
CLF = re.compile(rb"\[(\d{2})/(\w{3})/(\d{4}):(\d{2}):(\d{2}):(\d{2}) ([+-]\d{4})\]")


def wc_file(path):
    counts, nrec, tail = {}, 0, b""
    with gzip.open(path, "rb") as fh:
        while True:
            buf = fh.read(CHUNK)
            if not buf:
                break
            if tail:
                buf = tail + buf
            usable = len(buf) - (len(buf) % REC)
            tail = buf[usable:]
            if not usable:
                continue
            raw = np.frombuffer(buf, dtype=np.uint8, count=usable).reshape(-1, REC)
            ts = np.ascontiguousarray(raw[:, :4]).view(">u4").ravel()
            nrec += ts.size
            u, c = np.unique(ts, return_counts=True)
            for k, v in zip(u.tolist(), c.tolist()):
                counts[k] = counts.get(k, 0) + v
    return os.path.basename(path), nrec, len(tail), counts


def worldcup():
    files = sorted(glob.glob(f"{SRC}/WorldCup/wc_day*.gz"))
    merged, total, ragged = {}, 0, []
    with Pool(14) as pool:
        for name, nrec, leftover, counts in pool.imap_unordered(wc_file, files):
            total += nrec
            if leftover:
                ragged.append(name)
            for k, v in counts.items():
                merged[k] = merged.get(k, 0) + v
    print(f"WorldCup98: files={len(files)} records={total} ragged={ragged or 'none'}")
    return merged


def clarknet():
    counts, total, bad = {}, 0, 0
    for path in sorted(glob.glob(f"{SRC}/ClarkNet/clarknet_access_log_*.gz")):
        with gzip.open(path, "rb") as fh:
            for line in fh:
                total += 1
                m = CLF.search(line)
                if not m:
                    bad += 1
                    continue
                d, mon, y, H, M, S, tz = m.groups()
                e = calendar.timegm((int(y), MON[mon.decode()], int(d),
                                     int(H), int(M), int(S), 0, 0, 0))
                sign = -1 if tz[:1] == b"-" else 1
                e -= sign * (int(tz[1:3]) * 3600 + int(tz[3:5]) * 60)
                counts[e] = counts.get(e, 0) + 1
    print(f"ClarkNet: lines={total} unparsed={bad}")
    return counts


def emit(counts, folder, slug):
    sec = np.array(sorted(counts), dtype=np.int64)
    cnt = np.array([counts[s] for s in sec.tolist()], dtype=np.int64)
    outdir = f"{DST}/{folder}/derived"
    os.makedirs(outdir, exist_ok=True)
    print(f"  span {int(sec.min())}..{int(sec.max())} "
          f"({(int(sec.max())-int(sec.min()))/86400:.1f} days), "
          f"total {int(cnt.sum())} requests")
    for bucket, tag in ((1, "1s"), (60, "60s")):
        lo = int(sec.min()) - int(sec.min()) % bucket
        n = (int(sec.max()) - lo) // bucket + 1
        vals = np.zeros(n, dtype=np.int64)
        np.add.at(vals, ((sec - lo) // bucket).astype(np.int64), cnt)
        p = f"{outdir}/{slug}_requests_{tag}.csv"
        with open(p, "w") as fh:
            fh.write("epoch_utc,requests\n")
            fh.writelines(f"{lo + i * bucket},{v}\n"
                          for i, v in enumerate(vals.tolist()))
        print(f"  {os.path.basename(p):<32} rows={vals.size:>9}  "
              f"{os.path.getsize(p)/1e6:>7.1f} MB  "
              f"nonzero={100*(vals>0).mean():>5.1f}%  "
              f"mean={vals.mean():>9.1f}  peak={vals.max():>8}")


emit(clarknet(), "ClarkNet", "clarknet")
emit(worldcup(), "WorldCup", "worldcup98")
