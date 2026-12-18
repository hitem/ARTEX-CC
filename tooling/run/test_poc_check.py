"""Tests for poc_check.py (no network, no target): python3 -I -m unittest tooling/run/test_poc_check.py"""
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
TOOL = os.path.join(HERE, "poc_check.py")

# A script whose check depends on its input: the "response" is the argument it was given.
GOOD = """#!/usr/bin/env python3
import sys
resp = "role=admin" if len(sys.argv) < 2 else "role=user"
print(resp)
if "admin" in resp:
    print("POC-CONFIRMED other user's admin role readable")
    sys.exit(0)
sys.exit(1)
"""
ALWAYS = "#!/bin/sh\necho 'POC-CONFIRMED whatever'\nexit 0\n"
NEVER = "#!/bin/sh\necho 'status 403'\ngrep -q admin /dev/null && echo POC-CONFIRMED\nexit 1\n"
NO_MARKER = "#!/bin/sh\necho done\n"
SLOW = "#!/bin/sh\nsleep 30\necho POC-CONFIRMED\n"
EVAL_CODE = '#!/bin/sh\nX="echo POC-CONFIRMED"\neval "$X"\n# https://example.com/api\n'
EGRESS_EVAL = '#!/bin/sh\neval "$(egress env)"\n[ "$1" = control ] && exit 1\necho POC-CONFIRMED\n'
PIPE_TO_PY_C = "#!/bin/sh\n[ \"$1\" = control ] && exit 1\necho '{}' | python3 -c 'import sys,json; json.load(sys.stdin)'\necho POC-CONFIRMED\n"


class PocCheck(unittest.TestCase):
    def run_tool(self, source, *args, name="poc-1-test.sh"):
        d = tempfile.mkdtemp()
        p = os.path.join(d, name)
        with open(p, "w") as f:
            f.write(source)
        r = subprocess.run([sys.executable, "-I", TOOL, p, *args], capture_output=True, text=True)
        with open(os.path.join(d, name + ".check.json")) as f:
            return r, json.load(f)

    def test_verified_when_attack_passes_and_control_fails(self):
        r, res = self.run_tool(GOOD, name="poc-1-idor.py")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertTrue(r.stdout.startswith("PoC check: verified"))
        self.assertEqual(res["verdict"], "verified")
        self.assertEqual(res["interpreter"], "python3")

    def test_control_that_also_succeeds_proves_nothing(self):
        r, res = self.run_tool(ALWAYS)
        self.assertEqual(r.returncode, 1)
        self.assertIn("proves nothing", res["reason"])

    def test_attack_without_effect(self):
        r, res = self.run_tool(NEVER)
        self.assertEqual(res["verdict"], "not verified")
        self.assertIsNone(res["control"])

    def test_script_without_marker_is_not_run(self):
        r, res = self.run_tool(NO_MARKER)
        self.assertEqual(res["verdict"], "not verified")
        self.assertNotIn("attack", res)

    def test_timeout(self):
        r, res = self.run_tool(SLOW, "--timeout", "5")
        self.assertIn("did not finish in time", res["reason"])

    def test_refuses_code_built_at_run_time(self):
        r, res = self.run_tool(EVAL_CODE)
        self.assertEqual(r.returncode, 3)
        self.assertEqual(res["verdict"], "refused")
        self.assertEqual(res["hosts"], [])  # hosts in comments are not counted

    def test_allows_egress_env_and_data_into_python_c(self):
        for src in (EGRESS_EVAL, PIPE_TO_PY_C):
            r, res = self.run_tool(src)
            self.assertEqual(res["verdict"], "verified", res)

    def test_repeat_needs_every_attack_run(self):
        r, res = self.run_tool(GOOD, "--repeat", "3", name="poc-2.py")
        self.assertEqual(len(res["attack"]), 3)
        self.assertEqual(res["verdict"], "verified")


if __name__ == "__main__":
    unittest.main()
