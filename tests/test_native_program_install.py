"""The installer and MACH's native program, `mach` (bin/mach-installer's NATIVE): one program for every ported station.

It is published for macOS on Apple silicon only: there it is fetched and checked like the other programs and put at
.factory/bin/mach; anywhere else it is never fetched and never named. It is never kept from an earlier release: when this
release's copy cannot be put in place, the one already there is removed, so an older native program never runs beside
newer Python. Its .off files belong to /mach doctor. Until 0.50.0 the installer itself was .factory/bin/mach: an install
over that layout writes .factory/bin/mach-installer first and only then replaces or removes the old file, so an
interrupted install always leaves a working installer; the old script at that path is never run or taken for the
native program. No network: the release is a folder (MACH_NATIVE_URL), and the platform is faked."""
import json
import os
import subprocess
import sys
import unittest
import urllib.error
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import test_installer as ti  # noqa: E402

mach = ti.mach
ASSET = "mach-darwin-arm64"
OLD = "0.37.0"  # a release before this one (the checkout says 0.38.1 or later)


def program(version):
    """A stand-in for the native program: not a script, so the installer may take it for one (see answers())."""
    return b"\xcf\xfa\xed\xfe stand-in for MACH's native program: mach " + version.encode() + b"\n"


def answers(path):
    """What the stand-in would answer to --version, in place of running it (bin/mach-installer's native_version). A
    script is never run and never answers; the real native_version is tested in NativeVersionTest."""
    path = Path(path)
    if not path.is_file() or mach.is_script(path):
        return None
    words = path.read_bytes().split(b"mach ", 1)[-1].split()
    return words[0].decode() if words else None


class NativeBase(ti.Base):
    system, machine = "Darwin", "arm64"

    def setUp(self):
        super().setUp()
        system, machine = mach.platform.system, mach.platform.machine
        mach.platform.system, mach.platform.machine = (lambda: self.system), (lambda: self.machine)
        self.addCleanup(lambda: (setattr(mach.platform, "system", system), setattr(mach.platform, "machine", machine)))
        self.setenv("MACH_NATIVE", None)
        self.release = Path(self.tmp.name).resolve() / "release"
        self.release.mkdir()
        self.setenv("MACH_NATIVE_URL", self.release.as_uri())
        self.setenv("MACH_STUDIO_URL", None)
        self.setenv("MACH_FLOOR_URL", None)
        # A copy built in this checkout (apps/station/bin/mach) would be used instead; these tests are about the download.
        previous = mach.NATIVE_LOCAL_BUILD
        mach.NATIVE_LOCAL_BUILD = "apps/station/bin/no-such-build"
        self.addCleanup(setattr, mach, "NATIVE_LOCAL_BUILD", previous)
        previous_version = mach.native_version
        mach.native_version = answers
        self.addCleanup(setattr, mach, "native_version", previous_version)
        self.fetched = []
        real = mach.fetch

        def fetch(url):
            self.fetched.append(url)
            return real(url)
        mach.fetch = fetch
        self.addCleanup(setattr, mach, "fetch", real)
        self.version = mach.source_version(ti.ROOT)
        self.here = self.project / mach.NATIVE_DEST
        self.installer = self.project / mach.INSTALLER_DEST

    def publish(self, data=None, listed=None, native=True):
        """A release folder like the workflow makes: SHA256SUMS lists mach-studio, the source archive and, unless
        native=False, mach-darwin-arm64."""
        lines = [f"{mach.sha(b'studio')}  mach-studio-darwin-arm64", f"{mach.sha(b'src')}  mach-{self.version}-source.tar.gz"]
        if native:
            data = program(self.version) if data is None else data
            (self.release / ASSET).write_bytes(data)
            lines.append(f"{listed or mach.sha(data)}  {ASSET}")
        (self.release / mach.STUDIO_SUMS).write_text("\n".join(lines) + "\n", encoding="utf-8")
        return data

    def place(self, data=program("0.1.0")):
        """A native program already in the project, not in the install record (an older release's, say)."""
        self.here.parent.mkdir(parents=True, exist_ok=True)
        self.here.write_bytes(data)
        self.here.chmod(0o755)

    def manifest(self):
        return json.loads((self.project / mach.MANIFEST).read_text())

    def note(self, out):
        lines = [line for line in out.splitlines() if line.startswith("MACH's native program")]
        self.assertEqual(len(lines), 1, out)
        return lines[0]


class WhereItIsPublishedTest(NativeBase):
    def test_only_macos_on_apple_silicon_has_a_build(self):
        self.assertEqual(mach.program_asset(mach.NATIVE), ASSET)
        self.assertEqual((mach.NATIVE.name, mach.NATIVE.dest, mach.INSTALLER_DEST), ("mach", ".factory/bin/mach", ".factory/bin/mach-installer"))
        self.assertIn(mach.NATIVE, mach.PROGRAMS)
        self.assertTrue(mach.own_code(mach.NATIVE_DEST) and mach.own_code(mach.INSTALLER_DEST))
        for system, machine in (("Linux", "x86_64"), ("Linux", "aarch64"), ("Darwin", "x86_64"), ("Windows", "AMD64")):
            mach.platform.system, mach.platform.machine = (lambda s=system: s), (lambda m=machine: m)
            self.assertIsNone(mach.program_asset(mach.NATIVE), (system, machine))
        mach.platform.system, mach.platform.machine = (lambda: "Linux"), (lambda: "x86_64")
        self.assertEqual(mach.program_asset(mach.STUDIO), "mach-studio-linux-amd64")

    def test_the_local_build_is_the_station_programs(self):
        source = (ti.ROOT / "bin" / "mach-installer").read_text(encoding="utf-8")
        self.assertIn('NATIVE_LOCAL_BUILD = "apps/station/bin/mach"', source)


class InstallOnAppleSiliconTest(NativeBase):
    def test_install_downloads_checks_and_records_it(self):
        data = self.publish()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), data)
        self.assertTrue(os.access(self.here, os.X_OK))
        self.assertTrue(mach.is_script(self.installer), "the installer is beside it, under its own name")
        self.assertIn("MACH's native program was downloaded and checked against the release's checksum", self.note(out))
        self.assertIn(f"({ASSET}, MACH {self.version})", self.note(out))
        manifest = self.manifest()
        self.assertEqual(manifest["files"][mach.NATIVE_DEST], mach.sha(data))
        self.assertEqual(manifest["programs"][mach.NATIVE_DEST]["version"], self.version)
        self.assertEqual(manifest["programs"][mach.NATIVE_DEST]["asset"], ASSET)
        self.assertNotIn("is now .factory/bin/mach-installer", out, "a new install says nothing about the old name")
        code, out = self.mach("status")
        self.assertRegex(out, rf"mach:\s+the native program, MACH {self.version} \(\.factory/bin/mach\)")

    def test_scaffold_downloads_it_too_for_plugin_users(self):
        data = self.publish()
        code, out = self.mach("scaffold")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), data)

    def test_studio_url_alone_also_serves_it(self):
        data = self.publish()
        self.setenv("MACH_NATIVE_URL", None)
        self.setenv("MACH_STUDIO_URL", self.release.as_uri())
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), data)

    def test_a_build_in_this_checkout_is_used_without_downloading(self):
        mach.NATIVE_LOCAL_BUILD = ".claude-plugin/plugin.json"  # any real file in the checkout stands in for a built program
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), (ti.ROOT / ".claude-plugin/plugin.json").read_bytes())
        self.assertIn("MACH's native program was installed from this MACH checkout's own build.", out)
        self.assertEqual(self.fetched, [])

    def test_a_release_without_it_is_one_note_and_a_successful_install(self):
        self.publish(native=False)  # it lists mach-studio-* and mach-<version>-source.tar.gz, which also start with "mach-"
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        note = self.note(out)
        self.assertIn("does not include it; it is published from a later release", note)
        self.assertIn("Every station runs in Python here.", note)
        self.assertNotIn("error", out.lower())
        self.assertNotIn("Run the installer again", out)  # nothing to retry

    def test_a_wrong_checksum_is_refused_and_the_rest_still_installs(self):
        self.publish(listed="0" * 64)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        self.assertIn("does not match the release's published checksum, so it was refused.", self.note(out))
        self.assertIn("Every station runs in Python here. Run the installer again to retry.", out)
        self.assertNotIn(mach.NATIVE_DEST, self.manifest()["files"])
        self.assertTrue((self.project / ti.SKILL).is_file())

    def test_dry_run_downloads_and_removes_nothing(self):
        self.publish()
        self.place()
        code, out = self.mach("install", "--dry-run")
        self.assertEqual(code, 0, out)
        self.assertIn(f"Would download MACH's native program ({ASSET})", out)
        self.assertEqual(ti.snapshot(self.project), {mach.NATIVE_DEST: program("0.1.0")})


class NeverAnOlderOneTest(NativeBase):
    """When this release's native program cannot be put in place, the one already here goes, with one note."""

    def installed_from(self, version):
        """Install MACH with a native program the record says came with `version`."""
        self.publish(program(version))
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        if version != self.version:
            manifest = self.manifest()
            manifest["programs"][mach.NATIVE_DEST]["version"] = version
            (self.project / mach.MANIFEST).write_text(json.dumps(manifest))
        return self.here.read_bytes()

    def assert_removed(self, out):
        self.assertFalse(self.here.exists(), out)
        self.assertNotIn(mach.NATIVE_DEST, self.manifest()["files"])
        self.assertNotIn(mach.NATIVE_DEST, self.manifest().get("programs", {}))
        self.assertIn("Every station runs in Python here.", self.note(out))
        self.assertNotIn("The copy already installed was kept", out)
        self.assertTrue(self.installer.is_file())

    def test_a_release_without_it_removes_an_earlier_one(self):
        self.installed_from(OLD)
        self.publish(native=False)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assert_removed(out)
        self.assertIn(f"remove   {mach.NATIVE_DEST}", out)
        self.assertIn("The earlier copy at .factory/bin/mach was removed.", self.note(out))

    def test_a_failed_download_removes_an_earlier_one(self):
        self.installed_from(OLD)
        (self.release / ASSET).unlink()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assert_removed(out)
        self.assertIn(f"release v{self.version} does not have the file {ASSET}", out)

    def test_a_wrong_checksum_removes_an_earlier_one(self):
        self.installed_from(OLD)
        self.publish(program(self.version) + b"# tampered\n", listed="0" * 64)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assert_removed(out)

    def test_a_failed_provenance_check_removes_an_earlier_one(self):
        self.installed_from(OLD)
        self.publish()
        real = mach.check_provenance

        def refuse(program_, asset, data):
            raise mach.Fail(f"{asset} matched the release's checksum, but its build provenance did not verify")
        mach.check_provenance = refuse
        self.addCleanup(setattr, mach, "check_provenance", real)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assert_removed(out)

    def test_this_releases_copy_is_kept_when_the_network_is_down(self):
        data = self.installed_from(self.version)
        real = mach.fetch
        mach.fetch = lambda url: (_ for _ in ()).throw(urllib.error.URLError("offline"))
        self.addCleanup(setattr, mach, "fetch", real)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), data)
        self.assertIn("The copy already installed was kept.", self.note(out))

    def test_skipping_it_removes_even_this_releases_copy(self):
        for how in (("--no-native",), ()):
            self.installed_from(self.version)
            if not how:
                self.setenv("MACH_NATIVE", "skip")
            code, out = self.mach("install", *how)
            self.assertEqual(code, 0, out)
            self.assert_removed(out)
            self.assertIn("MACH's native program was not installed (skipped).", self.note(out))
            self.setenv("MACH_NATIVE", None)

    def test_one_the_record_does_not_list_is_removed_too(self):
        self.mach("install", "--no-native")
        self.publish(native=False)
        self.place()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        self.assertIn("The earlier copy at .factory/bin/mach was removed.", self.note(out))
        self.assertIn(f"remove   {mach.NATIVE_DEST} (not this release's native program)", out)

    def test_the_doctors_off_files_are_kept_and_uninstall_removes_them(self):
        self.installed_from(self.version)
        off = self.project / mach.NATIVE_OFF
        station_off = self.project / ".factory/bin/mach.build.off"
        off.write_text("On 2026-12-01, /mach doctor found that it was stopped by the system.\n")
        station_off.write_text("On 2026-12-01, /mach doctor switched the build station off.\n")
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertTrue(off.is_file() and station_off.is_file())
        self.assertNotIn(mach.NATIVE_OFF, self.manifest()["files"])
        code, out = self.mach("status")
        self.assertIn("switched off by /mach doctor (.factory/bin/mach.off), so every station runs in Python", out)
        off.unlink()
        code, out = self.mach("status")
        self.assertIn("switched off by /mach doctor for: build", out)
        off.write_text("x")
        code, out = self.mach("uninstall")
        self.assertEqual(code, 0, out)
        for dest in (mach.NATIVE_DEST, mach.NATIVE_OFF, ".factory/bin/mach.build.off", mach.INSTALLER_DEST):
            self.assertIn(f"remove   {dest}", out)
        self.assertEqual(list(self.project.iterdir()), [], out)


class OtherMachinesTest(NativeBase):
    """Linux, an Intel Mac: MACH is Python only there, exactly as before; nothing is fetched or said."""
    system, machine = "Linux", "x86_64"

    def test_nothing_is_fetched_or_said(self):
        self.publish()
        for command in ("install", "scaffold"):
            code, out = self.mach(command)
            self.assertEqual(code, 0, out)
            self.assertNotIn("native program", out.lower())
            self.assertNotIn(mach.NATIVE_DEST + " ", out)
        self.assertEqual([url for url in self.fetched if ASSET in url or "SHA256SUMS" in url], [])
        self.assertFalse(self.here.exists())
        code, out = self.mach("status")
        self.assertNotIn("mach:", out)
        code, out = self.mach("install", "--no-native")  # the flag is accepted and changes nothing
        self.assertEqual(code, 0, out)
        self.assertNotIn("native program", out.lower())

    def test_an_intel_mac_is_the_same(self):
        mach.platform.system, mach.platform.machine = (lambda: "Darwin"), (lambda: "x86_64")
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertNotIn("native program", out)
        self.assertEqual([url for url in self.fetched if ASSET in url], [])

    def test_programs_does_not_name_it(self):
        self.mach("install")
        code, out = self.mach("programs", "--json")
        self.assertEqual(code, 0, out)
        self.assertNotIn("mach", [result["name"] for result in json.loads(out)["programs"]])


class ProgramsCommandTest(NativeBase):
    """`mach-installer programs` brings the native program to the installed release, or removes it."""

    def setUp(self):
        super().setUp()
        self.setenv("MACH_NATIVE", "skip")
        self.mach("install")
        self.setenv("MACH_NATIVE", None)

    def programs(self):
        code, out = self.mach("programs", "--only", "mach", "--json")
        self.assertEqual(code, 0, out)
        return json.loads(out)["programs"][0]

    def test_an_older_one_is_replaced_after_its_checksum_passes(self):
        self.place(program("0.1.0"))
        data = self.publish()
        result = self.programs()
        self.assertEqual((result["updated"], result["version"], result["problem"]), (True, self.version, None))
        self.assertEqual(self.here.read_bytes(), data)
        self.assertEqual(self.manifest()["programs"][mach.NATIVE_DEST]["version"], self.version)

    def test_this_releases_one_is_kept(self):
        self.place(program(self.version))
        result = self.programs()
        self.assertEqual((result["updated"], result["problem"]), (False, None))
        self.assertEqual(self.fetched, [])

    def test_the_old_installer_at_that_path_is_never_taken_for_it(self):
        self.here.write_text(f"#!/usr/bin/env python3\n# mach {self.version}\n")
        data = self.publish()
        result = self.programs()
        self.assertTrue(result["updated"], result)
        self.assertEqual(self.here.read_bytes(), data)

    def test_an_older_one_that_cannot_be_replaced_is_removed_with_its_record(self):
        data = self.publish()
        self.assertTrue(self.programs()["updated"])  # installed and recorded
        self.here.write_bytes(program("0.1.0"))
        self.publish(data, listed="0" * 64)
        result = self.programs()
        self.assertFalse(result["updated"])
        self.assertIsNone(result["version"])
        self.assertIn("does not match the release's published checksum", result["problem"])
        self.assertTrue(result["problem"].endswith("The earlier file at .factory/bin/mach was removed. Every station runs in Python here."))
        self.assertFalse(self.here.exists())
        self.assertNotIn(mach.NATIVE_DEST, self.manifest()["files"])
        self.assertNotIn(mach.NATIVE_DEST, self.manifest().get("programs", {}))

    def test_skipping_it_removes_it(self):
        self.place(program(self.version))
        self.setenv("MACH_NATIVE", "skip")
        result = self.programs()
        self.assertIn("MACH_NATIVE is set to skip it", result["problem"])
        self.assertFalse(self.here.exists())

    def test_a_release_without_it_says_so_in_plain_words(self):
        self.place(program("0.1.0"))
        self.publish(native=False)
        code, out = self.mach("programs", "--only", "mach")
        self.assertEqual(code, 0, out)
        self.assertIn("mach: MACH could not fetch it: MACH", out)
        self.assertIn("published from a later release. The earlier file at .factory/bin/mach was removed. Every station runs in Python here.", out)
        self.assertFalse(self.here.exists())


class UpgradeFromTheOldLayoutTest(NativeBase):
    """An install of a release before 0.50.0 has its installer at .factory/bin/mach, and its record lists that path. The
    new installer is written first; only then is that path given the native program (a Mac, when it can be had) or
    removed (everywhere else). Interrupted between the two, a working installer is on disk."""

    def old_install(self):
        """What a release before 0.50.0 left: this MACH, but its installer at .factory/bin/mach, recorded there."""
        self.setenv("MACH_NATIVE", "skip")
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.setenv("MACH_NATIVE", None)
        old = b"#!/usr/bin/env python3\n# MACH's installer from 0.37.0\n" + self.installer.read_bytes()
        self.installer.unlink()
        self.here.write_bytes(old)
        self.here.chmod(0o755)
        manifest = self.manifest()
        manifest["version"] = OLD
        del manifest["files"][mach.INSTALLER_DEST]
        manifest["files"][mach.NATIVE_DEST] = mach.sha(old)
        manifest.get("programs", {}).pop(mach.NATIVE_DEST, None)
        (self.project / mach.MANIFEST).write_text(json.dumps(manifest))
        return old

    def new_installer(self):
        return (ti.ROOT / "bin" / "mach-installer").read_bytes()

    def assert_installer_works(self):
        self.assertEqual(self.installer.read_bytes(), self.new_installer())
        done = subprocess.run([sys.executable, str(self.installer), "status", "--project", str(self.project)], capture_output=True, text=True, timeout=120)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertIn("MACH ", done.stdout)

    def moved_note(self, out):
        return [line for line in out.splitlines() if "is now .factory/bin/mach-installer (it was .factory/bin/mach)" in line]

    def test_on_a_mac_the_native_program_takes_the_old_installers_place(self):
        self.old_install()
        data = self.publish()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), data)
        self.assert_installer_works()
        manifest = self.manifest()
        self.assertEqual(manifest["files"][mach.NATIVE_DEST], mach.sha(data))
        self.assertEqual(manifest["files"][mach.INSTALLER_DEST], mach.sha(self.new_installer()))
        self.assertEqual(manifest["programs"][mach.NATIVE_DEST]["version"], self.version)
        self.assertEqual(len(self.moved_note(out)), 1, out)
        self.assertLess(out.index(f"create   {mach.INSTALLER_DEST}"), out.index(f"update   {mach.NATIVE_DEST}"), "the installer is written first")
        code, out = self.mach("install")
        self.assertEqual(self.moved_note(out), [], "said once")

    def test_on_a_mac_without_the_native_program_the_old_installer_is_removed(self):
        self.old_install()
        self.publish(native=False)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        self.assert_installer_works()
        self.assertNotIn(mach.NATIVE_DEST, self.manifest()["files"])
        self.assertEqual(len(self.moved_note(out)), 1, out)
        self.assertIn("Every station runs in Python here.", self.note(out))

    def test_on_linux_the_old_installer_is_removed_and_the_new_name_said_once(self):
        mach.platform.system, mach.platform.machine = (lambda: "Linux"), (lambda: "x86_64")
        self.old_install()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        self.assert_installer_works()
        self.assertNotIn(mach.NATIVE_DEST, self.manifest()["files"])
        self.assertIn(mach.INSTALLER_DEST, self.manifest()["files"])
        self.assertEqual(self.moved_note(out), [f"MACH's installer is now {mach.INSTALLER_DEST} (it was .factory/bin/mach). For example: python3 {mach.INSTALLER_DEST} status"])
        self.assertNotIn("native program", out.lower())
        code, out = self.mach("install")
        self.assertEqual(self.moved_note(out), [])

    def test_an_install_without_a_record_still_moves_a_script_there(self):
        mach.platform.system, mach.platform.machine = (lambda: "Linux"), (lambda: "x86_64")
        self.old_install()
        (self.project / mach.MANIFEST).unlink()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        self.assertIn(f"remove   {mach.NATIVE_DEST} (the installer from before 0.50.0; it is now {mach.INSTALLER_DEST})", out)
        self.assertEqual(len(self.moved_note(out)), 1, out)

    def interrupted(self, when):
        """Run install, stopped (as by Ctrl-C) at `when`: a patch target that raises KeyboardInterrupt."""
        with when:
            with self.assertRaises(KeyboardInterrupt):
                self.mach("install")

    def test_a_mac_install_interrupted_before_the_native_program_replaces_the_old_installer(self):
        old = self.old_install()
        data = self.publish()
        real = os.replace

        def stop_at_the_native_program(source, target):
            if str(target) == str(self.here):
                raise KeyboardInterrupt
            return real(source, target)
        self.interrupted(mock.patch.object(mach.os, "replace", stop_at_the_native_program))
        self.assert_installer_works()
        self.assertEqual(self.here.read_bytes(), old, "the old file is untouched: the native program goes in by one rename")
        self.assertEqual([p.name for p in self.here.parent.iterdir() if p.name.startswith(".")], [], "no half-written file is left")
        code, out = self.mach("status")
        self.assertIn("the installer from before 0.50.0 is still there, not the native program", out)
        code, out = self.mach("install")  # the next install finishes it
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), data)
        self.assertEqual(len(self.moved_note(out)), 1, out)

    def test_a_linux_install_interrupted_before_the_old_installer_is_removed(self):
        mach.platform.system, mach.platform.machine = (lambda: "Linux"), (lambda: "x86_64")
        old = self.old_install()
        real = Path.unlink

        def stop_at_the_old_installer(path, *args, **kwargs):
            if str(path) == str(self.here):
                raise KeyboardInterrupt
            return real(path, *args, **kwargs)
        self.interrupted(mock.patch.object(Path, "unlink", stop_at_the_old_installer))
        self.assert_installer_works()
        self.assertEqual(self.here.read_bytes(), old)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        self.assert_installer_works()
        self.assertEqual(len(self.moved_note(out)), 1, out)


class NativeVersionTest(unittest.TestCase):
    """bin/mach-installer's native_version and is_script, unreplaced: a script at .factory/bin/mach is never run."""

    def test_a_script_is_never_run(self):
        with ti.tempfile.TemporaryDirectory() as tmp:
            marker = Path(tmp) / "ran"
            path = Path(tmp) / "mach"
            path.write_text(f'#!/bin/sh\ntouch "{marker}"\necho "mach 9.9.9"\n')
            path.chmod(0o755)
            self.assertTrue(mach.is_script(path))
            self.assertIsNone(mach.native_version(path))
            self.assertFalse(marker.exists())
            self.assertIsNone(mach.native_version(Path(tmp) / "absent"))

    def test_a_program_that_is_not_a_script_is_asked(self):
        with ti.tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "mach"
            path.write_bytes(b"\xcf\xfa\xed\xfe not really a program")
            path.chmod(0o755)
            self.assertFalse(mach.is_script(path))
            self.assertIsNone(mach.native_version(path), "it cannot run: not the native program")
            with mock.patch.object(mach.subprocess, "run", lambda *a, **k: subprocess.CompletedProcess(a, 0, "mach 0.50.0\nmore\n", "")):
                self.assertEqual(mach.native_version(path), "0.50.0")
            with mock.patch.object(mach.subprocess, "run", lambda *a, **k: subprocess.CompletedProcess(a, 0, "mach-installer 0.50.0\n", "")):
                self.assertIsNone(mach.native_version(path))


class ReleaseWorkflowTest(unittest.TestCase):
    """The release builds the native program on a macOS arm64 runner (it needs cgo), lists it in SHA256SUMS, smoke-tests it
    on macOS, attests it and publishes it, under the name the installer downloads; every list names it exactly."""

    def test_it_is_built_on_macos_listed_smoked_attested_and_published(self):
        workflow = (ti.ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        native = workflow[workflow.index("\n  native:\n"):workflow.index("\n  build:\n")]
        self.assertIn("runs-on: macos-latest", native)
        self.assertIn("cd apps/station && go vet ./... && go test ./...", native)
        self.assertIn(f'sh apps/station/build.sh "$PWD/dist/{ASSET}"', native)
        self.assertIn(f'test "$(dist/{ASSET} --version)" = "mach $VERSION"', native)
        self.assertIn(f"test \"$(dist/{ASSET} stations)\" = '[\"build\"]'", native)
        self.assertIn("name: native", native)
        build = workflow[workflow.index("\n  build:\n"):workflow.index("\n  smoke:\n")]
        self.assertIn("needs: native", build)
        self.assertLess(build.index("name: native"), build.index("> SHA256SUMS"), "downloaded before SHA256SUMS is written")
        self.assertIn(f'sha256sum mach-studio-* mach-observer-* {ASSET} "mach-$PLUGIN_VERSION-source.tar.gz" > SHA256SUMS', build)
        self.assertIn('"$work/src/bin/mach-installer" install', build)
        self.assertIn(f"native: {ASSET} }}", workflow)  # the macOS smoke machine
        self.assertIn('stations=$("dist/${{ matrix.native }}" stations)', workflow)
        self.assertIn(f"dist/{ASSET}\n", workflow[workflow.index("attest-build-provenance"):])
        self.assertIn(f"dist/mach-observer-* dist/{ASSET}; do", workflow)
        self.assertNotRegex(workflow, r"dist/mach-\*[^-]|mach-\* ", "no bare mach-* glob")
        self.assertIn("needs: [build, smoke]", workflow)
        self.assertEqual(mach.NATIVE.builds, ("darwin-arm64",))


if __name__ == "__main__":
    unittest.main()
