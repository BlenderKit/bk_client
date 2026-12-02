"""Compare repeated Go benchmarks collected on the same runner."""

import argparse
import math
import os
import re
import statistics
from pathlib import Path

METRICS = ("ns/op", "B/op", "allocs/op")
SAMPLE_COUNT = 5
REGRESSION_THRESHOLD = 2.0


def _parse_line(line: str) -> tuple[str, dict[str, float]]:
    match = re.fullmatch(r"(Benchmark\S+)\s+[1-9]\d*\s+(.+)", line)
    if match is None:
        raise ValueError(f"Invalid benchmark result: {line}")
    name = re.sub(r"-\d+$", "", match[1])
    values = match[2].split()
    if len(values) % 2:
        raise ValueError(f"Incomplete benchmark metrics: {line}")
    metrics = {}
    for value, unit in zip(values[::2], values[1::2], strict=True):
        if unit not in METRICS:
            continue
        number = float(value)
        if not math.isfinite(number) or number < 0 or unit in metrics:
            raise ValueError(f"Invalid metric {unit}: {line}")
        metrics[unit] = number
    if set(metrics) != set(METRICS):
        raise ValueError(f"Missing benchmark metrics: {line}")
    return name, metrics


def read_results(text: str) -> dict[str, dict[str, float]]:
    """Read median timing and allocation metrics from repeated Go output.

    Args:
        text: Output containing five samples per benchmark.

    Returns:
        Median metrics keyed by benchmark name, excluding the CPU suffix.

    Raises:
        ValueError: Results are invalid, missing, or incomplete.
    """
    samples: dict[str, dict[str, list[float]]] = {}
    for line in text.splitlines():
        if not line.startswith("Benchmark"):
            continue
        name, metrics = _parse_line(line)
        for unit, value in metrics.items():
            samples.setdefault(name, {}).setdefault(unit, []).append(value)

    if not samples:
        raise ValueError("No benchmark results found")
    results = {}
    for name, metrics in samples.items():
        results[name] = {}
        for unit, values in metrics.items():
            if len(values) != SAMPLE_COUNT:
                raise ValueError(f"{name} {unit}: expected {SAMPLE_COUNT} samples, got {len(values)}")
            results[name][unit] = statistics.median(values)
    return results


def compare_results(
    baseline: dict[str, dict[str, float]],
    current: dict[str, dict[str, float]],
) -> tuple[str, bool]:
    """Build a comparison report and determine whether the gate fails.

    Args:
        baseline: Base commit's median benchmark metrics.
        current: Head commit's median benchmark metrics.

    Returns:
        Markdown report and whether any ratio exceeds the threshold.

    Raises:
        ValueError: No benchmarks can be compared between the commits.
    """
    common = sorted(baseline.keys() & current.keys())
    if not common:
        raise ValueError("Base and head have no benchmarks in common")
    rows = [
        "## Same-runner performance comparison",
        "",
        "Five interleaved samples per commit; medians compared with a 200% threshold.",
        "",
        "| Benchmark | Metric | Base median | Head median | Ratio | Result |",
        "| --- | --- | ---: | ---: | ---: | --- |",
    ]
    failed = False
    for name in common:
        for unit in METRICS:
            before, after = baseline[name][unit], current[name][unit]
            ratio = after / before if before else (math.inf if after else 1.0)
            regression = ratio > REGRESSION_THRESHOLD
            failed |= regression
            rows.append(
                f"| `{name}` | {unit} | {before:g} | {after:g} | {ratio:.2f} | {'REGRESSION' if regression else 'OK'} |"
            )
    rows.extend(f"\nNew benchmark (no baseline): `{name}`" for name in sorted(current.keys() - baseline.keys()))
    rows.extend(f"\nRemoved benchmark: `{name}`" for name in sorted(baseline.keys() - current.keys()))
    return "\n".join(rows) + "\n", failed


def main() -> int:
    """Run the comparison and return a failing exit code for regressions.

    Returns:
        Zero on success, one when the regression threshold is exceeded.
    """
    parser = argparse.ArgumentParser()
    parser.add_argument("baseline", type=Path)
    parser.add_argument("current", type=Path)
    parser.add_argument("history_output", type=Path)
    args = parser.parse_args()
    try:
        baseline = read_results(args.baseline.read_text())
        current = read_results(args.current.read_text())
        summary, failed = compare_results(baseline, current)
    except ValueError as error:
        parser.exit(1, f"Benchmark comparison failed: {error}\n")

    print(summary)
    if summary_path := os.getenv("GITHUB_STEP_SUMMARY"):
        with open(summary_path, "a") as stream:
            stream.write(summary)
    args.history_output.write_text(
        "".join(
            f"{name}\t1\t" + "\t".join(f"{metrics[unit]:g} {unit}" for unit in METRICS) + "\n"
            for name, metrics in sorted(current.items())
        )
    )
    return int(failed)


if __name__ == "__main__":
    raise SystemExit(main())
