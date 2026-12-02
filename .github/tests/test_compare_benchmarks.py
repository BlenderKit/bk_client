"""Exercise the same-runner performance gate."""

import importlib.util
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location(
    "compare_benchmarks", Path(__file__).resolve().parents[1] / "compare_benchmarks.py"
)
benchmarks = importlib.util.module_from_spec(spec)
spec.loader.exec_module(benchmarks)


def _results(times, allocations=0, name="BenchmarkExample"):
    return "\n".join(f"{name}-2\t1000\t{time} ns/op\t{allocations} B/op\t{allocations} allocs/op" for time in times)


class TestBenchmarkComparison(unittest.TestCase):
    """Cover noisy samples, regression boundaries, and invalid input."""

    def test_outlier_does_not_trigger_regression(self):
        """Use medians rather than treating one outlier as a regression."""
        baseline = benchmarks.read_results(_results([10, 10, 10, 10, 10]))
        current = benchmarks.read_results(_results([10, 11, 10, 11, 100]))
        summary, failed = benchmarks.compare_results(baseline, current)
        self.assertFalse(failed)
        self.assertIn("| 10 | 11 | 1.10 | OK |", summary)

    def test_regression_threshold_and_zero_allocation_baseline(self):
        """Fail only above the threshold, including newly introduced allocations."""
        baseline = benchmarks.read_results(_results([10] * 5))
        for times, allocations, expected in (
            ([20] * 5, 0, False),
            ([20.1] * 5, 0, True),
            ([10] * 5, 1, True),
        ):
            with self.subTest(times=times, allocations=allocations):
                current = benchmarks.read_results(_results(times, allocations))
                _, failed = benchmarks.compare_results(baseline, current)
                self.assertEqual(failed, expected)

    def test_incomplete_or_invalid_results_fail(self):
        """Do not report missing, malformed, or incomplete samples as success."""
        for text in (
            "PASS",
            _results([10] * 4),
            _results([10] * 6),
            _results(["nan"] * 5),
            _results([-1] * 5),
            "BenchmarkExample-2 1000 10 ns/op",
        ):
            with self.subTest(text=text), self.assertRaises(ValueError):
                benchmarks.read_results(text)

    def test_new_and_removed_benchmarks_are_reported(self):
        """Report suite changes and reject comparisons with no shared benchmark."""
        baseline = benchmarks.read_results(_results([10] * 5))
        baseline.update(benchmarks.read_results(_results([10] * 5, name="BenchmarkOld")))
        current = benchmarks.read_results(_results([10] * 5))
        current.update(benchmarks.read_results(_results([10] * 5, name="BenchmarkNew")))
        summary, failed = benchmarks.compare_results(baseline, current)
        self.assertFalse(failed)
        self.assertIn("New benchmark (no baseline): `BenchmarkNew`", summary)
        self.assertIn("Removed benchmark: `BenchmarkOld`", summary)
        with self.assertRaises(ValueError):
            benchmarks.compare_results(
                {"BenchmarkOld": baseline["BenchmarkOld"]},
                {"BenchmarkNew": current["BenchmarkNew"]},
            )


if __name__ == "__main__":
    unittest.main()
