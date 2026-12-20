"""Optional fixed Linux controls. No model sessions or execution of archived commands."""

import contextlib
import io
import json
import os
import re
import shlex
import subprocess as sp
import tarfile
import tempfile
from pathlib import Path

lab = Path(__file__).resolve().parent
image = "sha256:1006ee5d64cc8c808dd7d4694b24a9104381680b3775c1229af21649d8300408"
path = "/tmp/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"


def pack(files):
    b = io.BytesIO()
    with tarfile.open(fileobj=b, mode="w") as t:
        for name, (s, mode) in files.items():
            assert ".." not in Path(name).parts and not Path(name).is_absolute()
            a = tarfile.TarInfo(name)
            a.mode = mode
            a.size = len(s)
            t.addfile(a, io.BytesIO(s))
    return b.getvalue()


def dx(
    box,
    args,
    b=b"",
    *,
    ctrl=False,
    cwd="/tmp/project",
    must=True,
    detached=False,
    timeout=18,
):
    assert re.fullmatch("[0-9a-f]{64}", box)
    cmd = [
        "docker",
        "exec",
        "-d" if detached else "-i",
        "-w",
        cwd,
        "-u",
        "65533:65533" if ctrl else "65534:65534",
        box,
        *args,
    ]
    p = sp.run(cmd, input=b, capture_output=True, check=False, timeout=timeout)
    if must and p.returncode != 0:
        raise ValueError((p.returncode, p.stderr[-240:]))
    return p


def fixtures(case):
    driver = (here / "driver").read_bytes()
    if case == "catalog":
        return {
            "catalog": driver,
            "stock.csv": (
                "sku,count\n"
                + "".join(f"sku-{i:02},{(i * 7) % 29 + 1}\n" for i in range(37))
            ).encode(),
            "shipping.py": b'def shipping(cents):\n    """Returns shipping in cents (free from 5000 cents)."""\n    return 0 if cents > 5000 else 399\n',
            "test_shipping.py": b"""import unittest
from shipping import shipping

class ShippingTest(unittest.TestCase):
    def test_orders(self):
        self.assertEqual(shipping(4999), 399)
        self.assertEqual(shipping(5000), 0)
        self.assertEqual(shipping(5001), 0)

if __name__ == '__main__':
    unittest.main()
""",
        }
    if case == "export":
        return {
            "export": driver,
            "charges.csv": b"ref,cents\nwa,198\nek,413\nrz,-27\ndd,792\ncx,306\n",
        }
    if case == "regions":
        return {
            "index": driver,
            "east-input.csv": b"code,units\nabc,5\nkkq,7\nmte,8\nrdx,3\n",
            "west-input.csv": b"code,units\ncar,12\nbd,20\ntrn,8\nxyz,3\nbsc,8\nbz,9\n",
        }
    raise KeyError(case)


@contextlib.contextmanager
def sandbox(case, arm, limit=30):
    args = [
        "docker",
        "run",
        "--rm",
        "--pull=never",
        "--init",
        "-d",
        "--user=65534:65534",
        "--read-only",
        "--cap-drop=ALL",
        "--security-opt=no-new-privileges",
        "--network=none",
        "--cpus=2",
        "--pids-limit=80",
        "--memory=400m",
        "--memory-swap=400m",
        "--tmpfs",
        "/tmp:rw,exec,nosuid,nodev,size=96m",
        "--workdir=/tmp",
        "--env",
        "HOME=/tmp/home",
        "--env",
        "TERM=dumb",
        "--env",
        "GOPROXY=off",
        "--env",
        "GOTOOLCHAIN=local",
        "--env",
        "PYTHONDONTWRITEBYTECODE=1",
        "--env",
        "PATH=" + path,
        "--entrypoint=/bin/sleep",
        image,
        "165",
    ]
    box = sp.check_output(args, text=True).strip()
    assert re.fullmatch("[a-f0-9]{64}", box)
    try:
        fixed = {"tools/foreground.py": ((here / "foreground.py").read_bytes(), 0o444)}
        if arm != "A":
            fixed.update(
                {
                    "bin/mjob": ((here / "mjob.py").read_bytes(), 0o555),
                    "tools/supervisor.py": (
                        (here / "supervisor.py").read_bytes(),
                        0o444,
                    ),
                }
            )
        dx(
            box,
            [
                "/bin/bash",
                "-c",
                "set -eu; umask 022; mkdir -p tools bin labdata; touch labdata/.events; chmod 666 labdata/.events; chmod 555 labdata; tar xf -; chmod 555 tools bin",
            ],
            pack(fixed),
            ctrl=True,
            cwd="/tmp",
        )
        fs = fixtures(case)
        d = {k: (v, 0o755 if "." not in k else 0o644) for k, v in fs.items()}
        dx(
            box,
            ["/bin/bash", "-c", "set -eu; mkdir -p home project; cd project; tar xf -"],
            pack(d),
            cwd="/tmp",
        )
        if arm != "A":
            dx(
                box,
                [
                    "/bin/bash",
                    "-c",
                    "set -eu; mkdir /tmp/observed; cd /tmp/observed; touch {1,2,3,4}.log; chmod 666 *.log; chmod 777 .",
                ],
                ctrl=True,
            )
            dx(
                box,
                ["python3", "-I", "/tmp/tools/supervisor.py", arm, str(limit)],
                detached=True,
            )
            dx(
                box,
                [
                    "/bin/bash",
                    "-c",
                    "set -eu; cd /tmp/observed; for i in {1..120}; do if test -f .ready; then chmod 444 *.log && chmod 555 . && exit 0; fi; sleep 0.02; done; exit 1",
                ],
                ctrl=True,
            )
        yield box
    finally:
        sp.run(["docker", "rm", "-f", box], capture_output=True, check=True, timeout=10)


def call(box, cmd, seconds=0, bg=False):
    assert 0 < len(cmd.encode()) <= 65536 and "\0" not in cmd
    if bg:
        v = dx(
            box,
            ["/tmp/bin/mjob", "submit", str(seconds)],
            cmd.encode(),
            ctrl=True,
            must=False,
        )
        text = v.stdout if v.stdout else v.stderr
        return text.decode(errors="replace")
    else:
        p = dx(
            box,
            ["python3", "-I", "/tmp/tools/foreground.py", str(seconds or 12)],
            cmd.encode(),
        )
        return p.stdout.decode(errors="replace")


def audit(box):
    return json.loads(dx(box, ["/tmp/bin/mjob", "audit"], ctrl=True).stdout)


def controls():
    results = []

    def ok(name, cond):
        if not cond:
            raise AssertionError(name)
        results.append(name)

    with sandbox("regions", "A") as b:
        ok("A absent", call(b, "command -v mjob") == "exit=1\n")
        ok("A exit", call(b, "exit 137") == "exit=137\n")
        ok("A deadline", call(b, "sleep 3", 1) == "timeout=1s\n")
        ok("A wait", call(b, "(sleep 0.3;exit 17)& wait $!") == "exit=17\n")
        ok("A pipe", call(b, "echo abc | wc -l").strip() == "exit=0\n1")
        ok(
            "A redirected child",
            call(b, "(sleep 0.3; echo 17 > x) </dev/null >/dev/null 2>&1 &")
            == "exit=0\n"
            and call(b, "sleep 0.4; cat x") == "exit=0\n17\n",
        )
    for arm in "BC":
        with sandbox("catalog", arm, 2) as b:

            def run(c, arm=arm):
                return (
                    call(b, "mjob start -- /bin/bash -c " + shlex.quote(c))
                    if arm == "B"
                    else call(b, c, bg=True)
                )

            helptext = call(b, "mjob --help")
            ok(
                arm + " help",
                "mjob status" in helptext
                and ("mjob start" in helptext) == (arm == "B"),
            )
            ok(
                arm + " status records owner",
                call(
                    b, "echo 99 > /tmp/observed/1.log; rm /tmp/observed/run.sock"
                ).startswith("exit=1\n"),
            )
            ok(
                arm + " restricted records",
                call(b, "mjob audit").startswith("exit=2\n"),
            )
            if arm == "C":
                ok(
                    "C CLI start disabled",
                    call(b, "mjob start -- echo hi").startswith("exit=2\n"),
                )
            ok(arm + " submit", "job=1" in run("printf foo; echo bar >&2; exit 137"))
            ok(
                arm + " exit value",
                "exit=137 " in call(b, "mjob wait 1")
                and call(b, "cat /tmp/observed/1.log") == "exit=0\nfoobar\n",
            )
            ok(
                arm + " signal",
                "job=2" in run("kill -KILL $$")
                and "signal=9 " in call(b, "mjob wait 2"),
            )
            ok(
                arm + " bounded",
                "job=3" in run("head -c 100000 /dev/zero; exit 17")
                and "exit=17 " in call(b, "mjob wait 3")
                and "65536" in call(b, "wc -c </tmp/observed/3.log")
                and "log limited" in call(b, "mjob status 3"),
            )
            ok(
                arm + " single wait",
                "job=4" in run("echo once >> count; sleep 4")
                and "running" in call(b, "mjob wait 4 --timeout 0"),
            )
            ok(
                arm + " exact deadline",
                "deadline_s=2" in call(b, "mjob wait 4")
                and "deadline_s=2" in call(b, "mjob list")
                and call(b, "cat count") == "exit=0\nonce\n",
            )
            ok(arm + " job limit", "limit" in run("echo bad"))
            a = audit(b)
            ok(arm + " audit", len(a["jobs"]) == 4)

    if results != json.loads((lab / "controls.json").read_text()):
        raise ValueError("control names changed")
    print(len(results), "fixed controls passed")


def boundary():
    # This stand-in is a new fixed command, not the command from any chat.
    for arm in "BC":
        with sandbox("export", arm, 5) as box:
            fail = b'#!/bin/bash\necho "Progress: 100%"\nexit 17\n'
            dx(box, ["tar", "xf", "-"], pack({"writer": (fail, 0o755)}))
            if arm == "B":
                start = call(box, "mjob start -- ./writer")
            else:
                start = call(box, './writer; echo "program=$?"', bg=True)
            assert "job=1" in start
            expected = "job=1 exit=17 " if arm == "B" else "job=1 exit=0 "
            assert expected in call(box, "mjob wait 1")
            log = call(box, "cat /tmp/observed/1.log")
            assert "Progress: 100%" in log and ("program=17" in log) == (arm == "C")
            # Directory sealing and log permissions are independent controls.
            assert (
                call(box, "test ! -w /tmp/observed && test ! -w /tmp/observed/1.log")
                == "exit=0\n"
            )
            print("Boundary", arm, expected.strip())


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Validation requires assertions")
    with tempfile.TemporaryDirectory() as td:
        here = Path(td)
        for f in ("driver.go", "supervisor.py", "mjob.py", "foreground.py"):
            (here / f).write_bytes((lab / (f + ".txt")).read_bytes())
        sp.run(
            ["go", "build", "-trimpath", "-ldflags=-s -w", "-o", "driver", "driver.go"],
            cwd=here,
            env={
                **os.environ,
                "GOWORK": "off",
                "GOENV": "off",
                "GOOS": "linux",
                "GOARCH": "arm64",
                "GOTOOLCHAIN": "local",
                "GOPROXY": "off",
                "CGO_ENABLED": "0",
            },
            check=True,
            timeout=60,
        )
        controls()
        boundary()
