"""The one way the tests call the build station's entry point. Normally that is build.py's `main`, in this process. With
MACH_STATION_NATIVE set to the path of the native program (apps/station, `mach`), the same arguments go to its build station and its
output and exit code come back the same way, so every test that drives the station through its commands checks both. A test
that replaces something inside build.py (a mock) says nothing about the Go program and is expected to differ there."""
import os
import subprocess
import sys


def build_main(build, argv):
    native = os.environ.get("MACH_STATION_NATIVE")
    if not native:
        return build.main(argv)
    done = subprocess.run([native, "build", *[str(item) for item in argv]], capture_output=True, text=True, errors="replace", stdin=subprocess.DEVNULL,
                          env={**os.environ, "MACH_STATION_UNFINISHED": "1"})
    sys.stdout.write(done.stdout)
    sys.stderr.write(done.stderr)
    return done.returncode
