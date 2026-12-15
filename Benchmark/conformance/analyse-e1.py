#!/usr/bin/env python3
"""analyse-e1.py -- decide what the E1 conformance run may claim, and emit T1.

`run-e1.sh` records; this file judges. The split is deliberate and is the
same one `run-probe.sh`/`analyse-probe.py` use for section 6: a harness
that both produced the numbers and graded them could not be trusted to
report its own failures, and the section 6 probe found two real defects
precisely because the grader was separate.

One table row per claim section 5.1 makes. A row is PASS only when the
observations carry positive evidence for it; a row with no evidence is
UNPROVEN, which is NOT a pass. The run as a whole `is_measurement` only
when every row is decided and none was decided on a stale read.

Usage:
    python3 -I analyse-e1.py RUN_DIR [RUN_DIR ...] [--out FILE] [--t1 FILE]
"""

import argparse
import json
import os
import re
import sys

# A served rate may sit this far from its target and still count as having
# followed it. The project's own achieved-rate figure (probe/README.md,
# calibration/check-run.py) is 0.05 of the target; set_rate is read against
# the same number rather than a second, looser one invented here.
RATE_TOLERANCE = 0.05

# A latency fault must move the observed p95 by at least this factor to
# count as "observable". The fault injector's own shaped delay is tens of
# milliseconds against a warm p95 of ~5ms, so 2x is a floor well inside
# what the mechanism produces -- it is a detectability threshold, not a
# claim about how large the injected delay is.
FAULT_LATENCY_FACTOR = 2.0

# After `clear`, the observed p95 must fall back to within this factor of
# the pre-fault healthy value to count as "reversible". Looser than the
# injection threshold on purpose: Prometheus' 10s rate window still has
# part of the faulted interval inside it for one window after the clear.
FAULT_RECOVERY_FACTOR = 1.5

DOMAIN_SERVICES = ("frontend", "catalog", "checkout", "orders")

PASS, FAIL, UNPROVEN = "PASS", "FAIL", "UNPROVEN"


class Row:
    def __init__(self, interface, claim):
        self.interface = interface
        self.claim = claim
        self.verdict = UNPROVEN
        self.evidence = []
        self.notes = []

    def decide(self, ok, evidence):
        self.verdict = PASS if ok else FAIL
        self.evidence.append(evidence)
        return ok

    def note(self, text):
        self.notes.append(text)

    def as_dict(self):
        return {
            "interface": self.interface,
            "claim": self.claim,
            "verdict": self.verdict,
            "evidence": self.evidence,
            "notes": self.notes,
        }


def load_run(run_dir):
    refusal = os.path.join(run_dir, "refusal.json")
    if os.path.exists(refusal):
        with open(refusal) as fh:
            return {"refused": True, "refusal": json.load(fh),
                    "run_id": os.path.basename(run_dir)}
    path = os.path.join(run_dir, "e1.json")
    if not os.path.exists(path):
        raise SystemExit(
            "analyse-e1: %s holds neither e1.json nor refusal.json -- it is "
            "not an E1 run directory" % run_dir)
    with open(path) as fh:
        doc = json.load(fh)
    doc["dir"] = run_dir
    return doc


def observations(doc, phase=None, label=None):
    out = []
    for o in doc.get("observations", []):
        if phase is not None and o.get("phase") != phase:
            continue
        if label is not None and o.get("label") != label:
            continue
        out.append(o)
    return out


def observations_matching(doc, phase_pattern, label):
    """Observations whose phase matches a regex, in recorded order.

    judge_metrics needs every fault_cycleN phase without knowing how many
    cycles the run used, which the fixed-phase `observations` cannot express.
    Order is the file's order, so cycle 1 stays cycle 1 in the evidence.
    """
    rx = re.compile(phase_pattern)
    return [o for o in doc.get("observations", [])
            if o.get("label") == label and rx.match(o.get("phase") or "")]


def one(doc, phase, label):
    found = observations(doc, phase, label)
    return found[-1]["value"] if found else None


def declared_resources_from_configmap(text):
    """The resources the ConfigMap declares, read without a YAML library.

    stdlib only, by project convention (`make verify` runs these suites
    under plain unittest with no third-party imports), so this reads the
    two fields it needs rather than parsing YAML in general.
    """
    out = {}
    name = None
    for line in text.splitlines():
        m = re.match(r"\s*-?\s*name:\s*([A-Za-z0-9-]+)\s*$", line)
        if m:
            name = m.group(1)
            continue
        if name is None:
            continue
        m = re.search(r"cpu_millicores:\s*(\d+)", line)
        if m:
            out.setdefault(name, {})["cpu_millicores"] = int(m.group(1))
        m = re.search(r"memory_mib:\s*(\d+)", line)
        if m:
            out.setdefault(name, {})["memory_mib"] = int(m.group(1))
    return out


def deployment_resources(deployments):
    out = {}
    for item in deployments.get("items", []):
        name = item.get("metadata", {}).get("name")
        containers = item.get("spec", {}).get("template", {}).get(
            "spec", {}).get("containers", [])
        if not name or not containers:
            continue
        limits = containers[0].get("resources", {}).get("limits", {})
        cpu = limits.get("cpu", "")
        mem = limits.get("memory", "")
        mcpu = None
        if cpu.endswith("m"):
            mcpu = int(cpu[:-1])
        elif cpu:
            mcpu = int(float(cpu) * 1000)
        mib = None
        if mem.endswith("Mi"):
            mib = int(mem[:-2])
        out[name] = {"cpu_millicores": mcpu, "memory_mib": mib}
    return out


def judge_metadata(doc, row):
    served = one(doc, "metadata", "served_metadata")
    listed = one(doc, "metadata", "listed_services")
    if served is None or listed is None:
        row.note("no Metadata observation was recorded")
        return
    services = served.get("services", [])
    domain = [s for s in services if not s.get("kind")]
    names = [s["name"] for s in domain]

    problems = []
    for s in domain:
        if "slo" not in s or "resources" not in s:
            problems.append("%s declares no %s" % (
                s.get("name"), "slo" if "slo" not in s else "resources"))
    if listed.get("services") != names:
        problems.append(
            "list_services() returned %r but Metadata declares %r" % (
                listed.get("services"), names))

    declared_names = {s.get("name") for s in services}
    for dep in served.get("dependencies", []) or []:
        for end in ("from", "to"):
            if dep.get(end) and dep[end] not in declared_names:
                problems.append("dependency names undeclared service %r"
                                % dep[end])

    # The part that is not self-consistency: does the cluster agree?
    cm_path = os.path.join(doc["dir"], doc.get(
        "configmap_metadata_path", "configmap-metadata.yaml"))
    dep_path = os.path.join(doc["dir"], doc.get(
        "deployments_path", "deployments.json"))
    stale = []
    if os.path.exists(cm_path):
        with open(cm_path) as fh:
            cm = declared_resources_from_configmap(fh.read())
        for s in domain:
            want = cm.get(s["name"])
            got = s.get("resources", {})
            if want and want != {k: got.get(k) for k in want}:
                stale.append(
                    "the API serves %s %r but the ConfigMap declares %r"
                    % (s["name"], got, want))
    if os.path.exists(dep_path):
        with open(dep_path) as fh:
            live = deployment_resources(json.load(fh))
        for s in domain:
            want = live.get(s["name"])
            got = s.get("resources", {})
            if want and want.get("memory_mib") is not None and \
                    want["memory_mib"] != got.get("memory_mib"):
                stale.append(
                    "%s declares memory_mib %s but its Deployment limit is "
                    "%sMi" % (s["name"], got.get("memory_mib"),
                              want["memory_mib"]))

    if stale:
        row.note(
            "STALE DECLARATION: the control plane loads Metadata once at "
            "startup and a ConfigMap update does not reload it, so these "
            "disagreements are a stale in-process copy, not a chart error. "
            "Roll the control-plane Deployment and re-run.")
        problems.extend(stale)

    row.decide(not problems, {
        "domain_services": names,
        "list_services_matches": listed.get("services") == names,
        "dependencies": len(served.get("dependencies", []) or []),
        "problems": problems,
    })


def judge_workload(doc, row):
    low = one(doc, "workload_low", "workload_status")
    high = one(doc, "workload_high", "workload_status")
    back = one(doc, "workload_back", "workload_status")
    if not all((low, high, back)):
        row.note("set_rate was not exercised at all three settings")
        return
    want_low, want_high = doc["rate_low"], doc["rate_high"]
    checks = []
    for label, obs, want in (("low", low, want_low),
                             ("high", high, want_high),
                             ("back", back, want_low)):
        target_ok = abs(obs.get("target_rate", 0) - want) < 1e-6
        achieved = obs.get("achieved_rate", 0)
        achieved_ok = achieved >= want * (1 - RATE_TOLERANCE)
        checks.append({
            "setting": label,
            "requested": want,
            "target_rate": obs.get("target_rate"),
            "achieved_rate": achieved,
            "target_followed": target_ok,
            "achieved_within_tolerance": achieved_ok,
        })
    moved = high.get("achieved_rate", 0) > low.get("achieved_rate", 0)
    returned = abs(back.get("achieved_rate", 0) - low.get(
        "achieved_rate", 0)) <= want_low * RATE_TOLERANCE * 2
    ok = all(c["target_followed"] and c["achieved_within_tolerance"]
             for c in checks) and moved and returned
    row.note(
        "set_rate is read against the project's own 0.05 achieved-rate "
        "tolerance, not a looser one invented here.")
    row.decide(ok, {"settings": checks, "achieved_rose_with_target": moved,
                    "returned_to_the_low_setting": returned})


# METRICS_DEFICIT_FLOOR_RPS is the margin by which the faulted mean
# offered_rate must exceed the faulted mean served_throughput before the
# Metrics row may pass. Stated BY VALUE, because a floor computed from
# whatever the run happened to record is not a floor.
#
# It sits between two measured scales, and the derivation is the point:
#
#   SIGNAL, the deficit a real fault forms. The queue is about rate x delay
#   requests, spread over the fixed 10s window every metricsquery rate()
#   uses: 50 req/s x 0.1s / 10s = 0.50 req/s. That is a CEILING on the
#   floor -- a floor set at the signal cannot be cleared by it.
#
#   NOISE, the difference between the two counters with no fault at all.
#   Measured at 0.367 req/s stdev, reaching 0.80, over 90 steady-state
#   samples of Benchmark/fault-magnitude/runs/. It is scrape MISALIGNMENT:
#   sampling the two counters a little apart contributes about
#   rate x misalignment / window to their rate difference. Note what that
#   means -- the noise scales with rate exactly as the signal does, so
#   raising the offered rate buys nothing. Measured, not assumed: a 150
#   req/s run (20261215T114806Z-catalog-100ms) moved SNR from 1.36 to 1.62.
#
# The noise is zero-mean (-0.009 over those 90 samples), so run-e1.sh
# repeats the transition FAULT_CYCLES times and this judge averages, which
# divides the noise by sqrt(n): 0.367 / sqrt(5) = 0.164 req/s. The floor is
# two of those sigma.
#
# What that buys, stated rather than implied: a run with NO real separation
# clears this floor about 2% of the time, and a run with the full predicted
# signal clears it about 85% of the time. Today's strict inequality lets a
# noise-only run through about half the time, which is what this replaces.
# The remaining 15% is why a below-floor run is UNPROVEN rather than FAIL.
METRICS_DEFICIT_FLOOR_RPS = 0.33

# The cycle count the floor's arithmetic assumes. Averaging fewer and
# comparing against the same floor would quietly weaken it, so judge_metrics
# refuses instead.
METRICS_MIN_CYCLES = 5

def judge_metrics(doc, row):
    svc = doc["service"]
    healthy = one(doc, "metrics_healthy", "metrics_" + svc)
    if healthy is None:
        row.note("no steady-state Metrics observation was recorded")
        return

    # One transition sample per inject/clear cycle. These, not the settled
    # fault, are what can carry the row: a latency fault that keeps pods
    # Ready re-converges to offered == served once the pipeline has filled.
    cycles = []
    for obs in observations_matching(doc, r"^fault_cycle\d+$", "metrics_" + svc):
        off = obs["value"].get("offered_rate")
        srv = obs["value"].get("served_throughput")
        if off is None or srv is None:
            continue
        cycles.append({
            "phase": obs["phase"],
            "offered_rate": off,
            "served_throughput": srv,
            "deficit": off - srv,
            # A cycle whose offered rate is 0 is not a small deficit, it is
            # no channel: the pods left the Service and Prometheus had
            # nothing to scrape. Counting it as deficit 0.0 would let a run
            # that silenced the scrape be carried by its other cycles.
            "blank": off == 0 and srv == 0,
        })

    both_live = (healthy.get("offered_rate", 0) > 0 and
                 healthy.get("served_throughput", 0) > 0)
    row.note(
        "At a healthy steady state with a zero error rate the two values "
        "legitimately COINCIDE, so agreement is not evidence that they are "
        "forced equal. What carries this row is the faulted phase, where "
        "they part company -- only separate counters can do that.")
    row.note(
        "Bounded evidence, stated rather than implied: a windowed deficit is "
        "equally consistent with ONE counter sampled with lag. What it shows "
        "is a pipeline filling, not that two counters exist independently. "
        "The three-counter identity that would settle it needs "
        "cloudbench_requests_failed_total, which deferred-work.md names and "
        "this spec puts out of scope.")

    evidence = {
        "cycles": cycles,
        "both_nonzero": both_live,
        "floor_rps": METRICS_DEFICIT_FLOOR_RPS,
        "min_cycles": METRICS_MIN_CYCLES,
    }

    blank = [c for c in cycles if c["blank"]]
    if blank:
        row.note(
            "%d of %d transition samples read 0.0 for BOTH values: the fault "
            "took the pods out of the Service, so Prometheus had no target "
            "to scrape. That is not a small deficit, it is no channel, and "
            "the remaining cycles may not carry the row on its behalf. "
            "UNPROVEN. The remedy is a delay small enough to keep the pods "
            "Ready, which is what faultDaemon.latencyDelay and the render "
            "bound in templates/_fault.tpl now provide -- NOT a switch to "
            "cpu-stress, which this note used to recommend and which is "
            "measured to move p95 not at all (4.75 -> 4.75 -> 4.75, "
            "spec-observable-latency-fault Non-goals)." % (
                len(blank), len(cycles)))
        evidence["blank_cycles"] = len(blank)
        row.evidence.append(evidence)
        return

    if len(cycles) < METRICS_MIN_CYCLES:
        row.note(
            "only %d transition sample(s) were recorded, and the floor's "
            "arithmetic assumes %d: averaging fewer against the same floor "
            "would quietly weaken it. UNPROVEN." % (
                len(cycles), METRICS_MIN_CYCLES))
        # A run whose fault silenced the scrape altogether deserves the
        # existing diagnosis, not just a count.
        settled = one(doc, "fault_injected", "metrics_" + svc)
        if settled is not None and (settled.get("offered_rate") or 0) == 0:
            row.note(
                "and the faulted phase could not have shown it: both values "
                "read 0.0 because the fault took the pods out of the "
                "Service, so Prometheus had no target to scrape.")
        row.evidence.append(evidence)
        return

    deficits = [c["deficit"] for c in cycles]
    mean = sum(deficits) / len(deficits)
    evidence["mean_deficit_rps"] = mean
    evidence["cycles_counted"] = len(cycles)

    # `<=`: a mean exactly at the floor does not clear it. Not pinned by a
    # test, and test_e1.py says why -- 0.33 is not representable, so a
    # fixture cannot land a mean on it. The cases either side are.
    if mean <= METRICS_DEFICIT_FLOOR_RPS:
        row.note(
            "the mean transition deficit over %d cycles is %.3f req/s, which "
            "does not clear the %.2f req/s floor, so the claim is not "
            "disproven but it is also not shown: UNPROVEN, not PASS. At this "
            "operating point the measured noise alone reaches 0.80 req/s, "
            "which is why the floor exists." % (
                len(cycles), mean, METRICS_DEFICIT_FLOOR_RPS))
        if mean <= 0:
            row.note(
                "the mean is at or below zero: served kept pace with or "
                "exceeded offered, so nothing parted company at all.")
        row.evidence.append(evidence)
        return

    row.note(
        "the mean transition deficit over %d cycles is %.3f req/s, clearing "
        "the %.2f req/s floor. The floor sits two noise-sigma above zero and "
        "below the %.2f req/s a real queue is predicted to form, so this is "
        "a separation rather than a sample that happened to differ." % (
            len(cycles), mean, METRICS_DEFICIT_FLOOR_RPS,
            (doc.get("fault_rate") or 0) * 0.1 / 10.0))
    row.decide(both_live, evidence)


def judge_lifecycle(doc, row):
    before = one(doc, "lifecycle", "resources_before_scale")
    after = one(doc, "lifecycle", "resources_after_scale")
    output = one(doc, "lifecycle", "scale_out_output")
    if before is None or after is None:
        row.note("scale() was not exercised")
        return
    want = before.get("replicas_desired", 0) + 1
    desired_ok = after.get("replicas_desired") == want
    ready_ok = after.get("replicas_ready") == want
    refused = bool(output) and "autoscaler_owned" in str(output)
    if refused:
        row.note(
            "scale() was refused autoscaler_owned -- that is the CORRECT "
            "behaviour with the marker set and is what the section 6 probe "
            "rests on, but it means this run never exercised the interface")
    row.decide(desired_ok and ready_ok and not refused, {
        "replicas_desired_before": before.get("replicas_desired"),
        "replicas_desired_after": after.get("replicas_desired"),
        "replicas_ready_after": after.get("replicas_ready"),
        "requested": want,
        "scale_output": output,
    })


def judge_fault(doc, row):
    """Did inject/clear work, and was its effect observable and reversible?

    "Observable" is NOT synonymous with "visible in the RED metrics". A
    network fault can remove the pods from the Service -- the readiness
    probe is on the same delayed path as everything else -- and Prometheus
    does not scrape unready endpoints, so the RED channel reads a flat
    zero. A zero there means "no scrape target", not "no traffic", and
    reporting it as a failed Fault interface would be wrong: inject and
    clear both did exactly what they claim.

    Measured 2026-12-14: `latency` injects fault-daemon's fixed 250ms netem
    delay (cmd/fault-daemon/main.go) on every packet, and catalog's
    readiness probe allows 1s with failureThreshold 3. Under load a fresh
    connection pays the delay on SYN, SYN-ACK, request and response, so the
    budget goes three times running and all pods leave the Service. The
    constant's own comment says it was chosen to be "unambiguously visible
    in get_metrics's p95/error-rate output"; it was never held against the
    probe budget, and the probe wins.

    So this row reads the effect through whichever channel carried it, and
    names the channel. What it will not do is pass a run where the fault
    was invisible everywhere, or where it did not reverse.
    """
    svc = doc["service"]
    # Prefer the reduced-rate baseline the fault phase records: comparing
    # a faulted p95 at one rate against a healthy p95 at another would mix
    # a rate change into the fault's effect and call the sum "the fault".
    healthy = (one(doc, "fault_baseline", "metrics_" + svc) or
               one(doc, "metrics_healthy", "metrics_" + svc))
    faulted = one(doc, "fault_injected", "metrics_" + svc)
    cleared = one(doc, "fault_cleared", "metrics_" + svc)
    res_healthy = (one(doc, "fault_baseline", "resources_" + svc) or
                   one(doc, "metrics_healthy", "resources_" + svc))
    res_faulted = one(doc, "fault_injected", "resources_" + svc)
    res_cleared = one(doc, "fault_cleared", "resources_" + svc)
    st_injected = one(doc, "fault_injected", "fault_status_" + svc)
    st_cleared = one(doc, "fault_cleared", "fault_status_" + svc)
    if not all((healthy, faulted, cleared, st_injected, st_cleared)):
        row.note("inject/clear was not exercised end to end")
        return

    want_type = doc.get("fault_type", "latency")
    reported = (st_injected.get("fault_type") == want_type and
                len(st_injected.get("pod_names") or []) > 0)
    gone = (not st_cleared.get("fault_type") and
            not (st_cleared.get("pod_names") or []))

    base = healthy.get("p95_ms") or 0.0
    hurt = faulted.get("p95_ms") or 0.0
    back = cleared.get("p95_ms") or 0.0

    # Did the RED channel go blank rather than move? Offered reading
    # exactly zero while the generator was still sending is the signature.
    offered_faulted = faulted.get("offered_rate") or 0.0
    wl_faulted = one(doc, "fault_injected", "workload_status") or {}
    still_sending = (wl_faulted.get("achieved_rate") or 0.0) > 0
    red_blank = offered_faulted == 0.0 and still_sending

    ready_collapsed = False
    ready_recovered = False
    if res_faulted and res_healthy and res_cleared:
        ready_collapsed = (
            (res_faulted.get("replicas_ready") or 0) <
            (res_faulted.get("replicas_desired") or 0))
        ready_recovered = (
            (res_cleared.get("replicas_ready") or 0) ==
            (res_cleared.get("replicas_desired") or 0) and
            (res_cleared.get("replicas_ready") or 0) > 0)

    if red_blank:
        row.note(
            "THE RED CHANNEL WENT BLANK, NOT HIGH: offered_rate read 0.0 "
            "while the generator was still achieving %.2f req/s. The fault "
            "took every pod out of the Service (replicas_ready %s of %s), "
            "and Prometheus does not scrape unready endpoints, so a zero "
            "here is an absent scrape target rather than absent traffic. "
            "This is the Ready-is-not-able mechanism of section 5.3's F3 "
            "arriving from the fault side, and it is a finding in its own "
            "right -- not a failure of inject/clear."
            % ((wl_faulted.get("achieved_rate") or 0.0),
               (res_faulted or {}).get("replicas_ready"),
               (res_faulted or {}).get("replicas_desired")))

    if base <= 0 and not red_blank:
        row.note(
            "the healthy p95 read 0.0ms -- at this rate a warm pod's p95 "
            "sits inside metricsmw's first histogram bucket (5ms "
            "boundary), so a zero means 'below the first bucket', not "
            "'instant'. See probe/README.md figure 1.")

    # Channel 1: the RED metrics, usable only when they did not go blank.
    red_observable = False
    red_reversible = False
    if not red_blank:
        if base > 0:
            red_observable = hurt >= base * FAULT_LATENCY_FACTOR
            red_reversible = back <= base * FAULT_RECOVERY_FACTOR
        else:
            red_observable = hurt > 0
            red_reversible = back <= max(hurt / FAULT_LATENCY_FACTOR, 1e-9)

    # Channel 2: the replica-readiness series, which the same Metrics port
    # serves and which a network fault cannot silence -- it is read from
    # the API server and metrics-server, not from the faulted pods.
    ready_observable = ready_collapsed
    ready_reversible = ready_collapsed and ready_recovered

    if red_observable:
        channel = "RED metrics (p95 %.2f -> %.2f -> %.2f ms)" % (
            base, hurt, back)
        observable, reversible = red_observable, red_reversible
    elif ready_observable:
        channel = "replica readiness (%s -> %s -> %s of desired)" % (
            (res_healthy or {}).get("replicas_ready"),
            (res_faulted or {}).get("replicas_ready"),
            (res_cleared or {}).get("replicas_ready"))
        observable, reversible = ready_observable, ready_reversible
        row.note(
            "this row is carried by the readiness series, not by the RED "
            "metrics. Section 5.1 may say inject/clear is observable and "
            "reversible through the Metrics port; it may NOT say the "
            "latency itself was measured, because the fault silenced the "
            "channel that would have measured it.")
    else:
        channel = "none"
        observable, reversible = False, False
        row.note(
            "the fault produced no observable effect in either the RED "
            "metrics or the readiness series")

    row.decide(reported and gone and observable and reversible, {
        "fault_type": want_type,
        "status_while_injected": st_injected,
        "status_after_clear": st_cleared,
        "p95_healthy_ms": base,
        "p95_faulted_ms": hurt,
        "p95_after_clear_ms": back,
        "offered_rate_faulted": offered_faulted,
        "generator_still_sending": still_sending,
        "red_channel_blank": red_blank,
        "replicas_ready_healthy": (res_healthy or {}).get("replicas_ready"),
        "replicas_ready_faulted": (res_faulted or {}).get("replicas_ready"),
        "replicas_ready_cleared": (res_cleared or {}).get("replicas_ready"),
        "reported_by_the_fault_port": reported,
        "cleared_from_the_fault_port": gone,
        "observed_through": channel,
        "observable": observable,
        "reversible": reversible,
    })


def judge(doc):
    rows = [
        Row("Metadata", "the declaration is internally consistent and the "
                        "cluster agrees with it"),
        Row("Workload", "set_rate moves the offered rate"),
        Row("Metrics", "offered and served are distinct values from "
                       "separate counters"),
        Row("Lifecycle", "scale() moves the replica count"),
        Row("Fault", "inject/clear is observable and reversible"),
    ]
    judge_metadata(doc, rows[0])
    judge_workload(doc, rows[1])
    judge_metrics(doc, rows[2])
    judge_lifecycle(doc, rows[3])
    judge_fault(doc, rows[4])
    decided = all(r.verdict != UNPROVEN for r in rows)
    passed = all(r.verdict == PASS for r in rows)
    return {
        "run_id": doc.get("run_id", os.path.basename(doc.get("dir", ""))),
        "service": doc.get("service"),
        "rows": [r.as_dict() for r in rows],
        "all_rows_decided": decided,
        "all_rows_pass": passed,
        "is_measurement": decided,
        "may_be_quoted_as_t1": decided and passed,
    }


def t1_markdown(results):
    lines = ["| Interface | Claim | Verdict | Evidence |",
             "|---|---|---|---|"]
    for res in results:
        if res.get("refused"):
            continue
        for row in res["rows"]:
            ev = ""
            if row["evidence"]:
                e = row["evidence"][-1]
                if row["interface"] == "Workload":
                    ev = "; ".join(
                        "%s: target %s, achieved %.2f" % (
                            c["setting"], c["target_rate"],
                            c["achieved_rate"] or 0)
                        for c in e.get("settings", []))
                elif row["interface"] == "Metrics":
                    # CAP-5 wants the floor and its derivation legible in the
                    # artifact, so T1 carries the mean, the floor and the
                    # cycle count rather than every cycle's pair. The cycles
                    # themselves are in e1.json's evidence.
                    if e.get("mean_deficit_rps") is None:
                        ev = "no transition deficit was averaged (%d of %d cycles recorded%s)" % (
                            len(e.get("cycles", [])), e.get("min_cycles", 0),
                            ", %d blank" % e["blank_cycles"]
                            if e.get("blank_cycles") else "")
                    else:
                        ev = ("mean transition deficit %.3f req/s over %d cycles, "
                              "floor %.2f req/s" % (
                                  e["mean_deficit_rps"], e["cycles_counted"],
                                  e["floor_rps"]))
                elif row["interface"] == "Lifecycle":
                    ev = "replicas %s -> %s, %s ready" % (
                        e.get("replicas_desired_before"),
                        e.get("replicas_desired_after"),
                        e.get("replicas_ready_after"))
                elif row["interface"] == "Fault":
                    ev = "%s injected and cleared; observed through %s" % (
                        e.get("fault_type"), e.get("observed_through"))
                    if e.get("red_channel_blank"):
                        ev += " (RED channel blank: pods left the Service)"
                else:
                    probs = e.get("problems") or []
                    ev = ("%d domain services, %d dependencies"
                          % (len(e.get("domain_services") or []),
                             e.get("dependencies") or 0))
                    if probs:
                        ev += "; " + "; ".join(probs)
            lines.append("| %s | %s | **%s** | %s |" % (
                row["interface"], row["claim"], row["verdict"], ev))
    return "\n".join(lines)


def main(argv=None):
    ap = argparse.ArgumentParser()
    ap.add_argument("run_dirs", nargs="+")
    ap.add_argument("--out")
    ap.add_argument("--t1")
    args = ap.parse_args(argv)

    results = []
    worst = 0
    for d in args.run_dirs:
        doc = load_run(d)
        if doc.get("refused"):
            print("== %s REFUSED: %s" % (
                doc["run_id"], doc["refusal"].get("reason", "").strip()))
            results.append({"run_id": doc["run_id"], "refused": True,
                            "refusal": doc["refusal"],
                            "is_measurement": False})
            worst = max(worst, 1)
            continue
        res = judge(doc)
        results.append(res)
        print("== %s  (service %s)" % (res["run_id"], res["service"]))
        for row in res["rows"]:
            print("   [%s] %s -- %s" % (
                row["verdict"], row["interface"], row["claim"]))
            for note in row["notes"]:
                print("      note: %s" % note)
        print("   is_measurement: %s; may be quoted as T1: %s"
              % (res["is_measurement"], res["may_be_quoted_as_t1"]))
        if not res["may_be_quoted_as_t1"]:
            worst = max(worst, 1)

    table = t1_markdown(results)
    print()
    print("== T1")
    print(table)

    payload = {"runs": results, "t1_markdown": table}
    if args.out:
        with open(args.out, "w") as fh:
            json.dump(payload, fh, indent=1)
            fh.write("\n")
    if args.t1:
        with open(args.t1, "w") as fh:
            fh.write(table + "\n")
    return worst


if __name__ == "__main__":
    sys.exit(main())
