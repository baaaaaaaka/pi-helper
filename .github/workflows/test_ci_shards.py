import pathlib
import re
import subprocess
import sys
import unittest


ROOT = pathlib.Path(__file__).resolve().parents[2]
MAX_COMMAND_SECONDS = 120


class ShardTests(unittest.TestCase):
    def test_race_groups_cover_original_packages_once(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        matrix = re.search(r"^        shard: \[([^]]+)\]$", workflow, re.M)
        self.assertIsNotNone(matrix)
        groups_in_ci = matrix.group(1).split(", ")
        self.assertCountEqual(groups_in_ci, ["engine", "store", "asr", "rest"])
        original = self.run_command("go", "list", "./...").splitlines()
        groups = [self.run_command("bash", "scripts/ci-race.sh", group, "--plan").splitlines()
                  for group in groups_in_ci]
        selected = [package for group in groups for package in group]
        self.assertTrue(all(groups), groups)
        self.assertEqual(len(selected), len(set(selected)), "package repeated")
        self.assertEqual(set(original), set(selected), "package omitted or added")

    def test_e2e_shards_partition_every_scenario_name_exactly_once(self):
        listing = self.run_command("go", "test", "-race", "-count=1", "-list", "^Test", "./e2e/scenarios/...")
        names = [line for line in listing.splitlines() if line.startswith("Test")]
        new_name = "TestNewScenarioShardFixture"
        extended = "\n".join(reversed(names + [new_name])) + "\n"
        shards = []
        new_names = []
        for index in range(3):
            args = (sys.executable, ".github/workflows/e2e-shard.py", str(index))
            pattern = self.run_command(*args, input=listing).strip()
            selected = [name for name in names if re.search(pattern, name)]
            self.assertTrue(selected, index)
            new_pattern = self.run_command(*args, input=extended).strip()
            self.assertEqual(selected, [name for name in names if re.search(new_pattern, name)])
            if re.search(new_pattern, new_name):
                new_names.append(new_name)
            shards.extend(selected)
        self.assertCountEqual(shards, names)
        self.assertEqual(new_names, [new_name])

    def test_e2e_shard_fails_on_empty_selection(self):
        run = subprocess.run([sys.executable, ".github/workflows/e2e-shard.py", "0"],
                             cwd=ROOT, input="ok\tpackage\t0.005s\n", text=True,
                             capture_output=True, timeout=MAX_COMMAND_SECONDS)
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("selected no tests", run.stderr)

    def run_command(self, *args, input=None):
        return subprocess.check_output(args, cwd=ROOT, input=input, text=True, timeout=MAX_COMMAND_SECONDS)


if __name__ == "__main__":
    unittest.main()
