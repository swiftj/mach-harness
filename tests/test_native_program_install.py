"""The installer and mach-build, the build station as a native program (bin/mach's NATIVE).

It is published for macOS on Apple silicon only: there it is fetched and checked like the other programs; anywhere else
it is never fetched and never named. It is never kept from an earlier release: when this release's copy cannot be put in
place, the one already in .factory/bin/ is removed, so an older native program never runs beside newer Python. Its
.off file belongs to /mach doctor. No network: the release is a folder (MACH_NATIVE_URL), and the platform is faked."""
import json
import os
import sys
import unittest
import urllib.error
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import test_installer as ti  # noqa: E402

mach = ti.mach
ASSET = "mach-build-darwin-arm64"


def program(version):
    """A stand-in for mach-build: it answers --version as the real one does."""
    return f'#!/bin/sh\n[ "$1" = --version ] && echo "mach-build {version}"\n'.encode()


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
        # A copy built in this checkout (apps/build/bin/mach-build) would be used instead; these tests are about the download.
        previous = mach.BUILD_LOCAL_BUILD
        mach.BUILD_LOCAL_BUILD = "apps/build/bin/no-such-build"
        self.addCleanup(setattr, mach, "BUILD_LOCAL_BUILD", previous)
        self.fetched = []
        real = mach.fetch

        def fetch(url):
            self.fetched.append(url)
            return real(url)
        mach.fetch = fetch
        self.addCleanup(setattr, mach, "fetch", real)
        self.version = mach.source_version(ti.ROOT)
        self.here = self.project / mach.BUILD_DEST

    def publish(self, data=None, listed=None, native=True):
        """A release folder like the workflow makes: SHA256SUMS lists mach-studio and, unless native=False, mach-build."""
        lines = [f"{mach.sha(b'studio')}  mach-studio-darwin-arm64"]
        if native:
            data = program(self.version) if data is None else data
            (self.release / ASSET).write_bytes(data)
            lines.append(f"{listed or mach.sha(data)}  {ASSET}")
        (self.release / mach.STUDIO_SUMS).write_text("\n".join(lines) + "\n", encoding="utf-8")
        return data

    def place(self, data=program("0.1.0")):
        """A mach-build already in the project, not in the install record (an older release's, say)."""
        self.here.parent.mkdir(parents=True, exist_ok=True)
        self.here.write_bytes(data)
        self.here.chmod(0o755)

    def manifest(self):
        return json.loads((self.project / mach.MANIFEST).read_text())

    def note(self, out):
        lines = [line for line in out.splitlines() if "native build station" in line or "mach-build" in line and "build station" in line]
        self.assertEqual(len(lines), 1, out)
        return lines[0]


class WhereItIsPublishedTest(NativeBase):
    def test_only_macos_on_apple_silicon_has_a_build(self):
        self.assertEqual(mach.program_asset(mach.NATIVE), ASSET)
        self.assertEqual(mach.NATIVE.dest, ".factory/bin/mach-build")
        self.assertIn(mach.NATIVE, mach.PROGRAMS)
        self.assertTrue(mach.own_code(mach.BUILD_DEST))
        for system, machine in (("Linux", "x86_64"), ("Linux", "aarch64"), ("Darwin", "x86_64"), ("Windows", "AMD64")):
            mach.platform.system, mach.platform.machine = (lambda s=system: s), (lambda m=machine: m)
            self.assertIsNone(mach.program_asset(mach.NATIVE), (system, machine))
        # The other programs are published where they were.
        mach.platform.system, mach.platform.machine = (lambda: "Linux"), (lambda: "x86_64")
        self.assertEqual(mach.program_asset(mach.STUDIO), "mach-studio-linux-amd64")


class InstallOnAppleSiliconTest(NativeBase):
    def test_install_downloads_checks_and_records_it(self):
        data = self.publish()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), data)
        self.assertTrue(os.access(self.here, os.X_OK))
        self.assertIn(f"The native build station was downloaded and checked against the release's checksum", self.note(out))
        self.assertIn(f"({ASSET}, MACH {self.version})", self.note(out))
        manifest = self.manifest()
        self.assertEqual(manifest["files"][mach.BUILD_DEST], mach.sha(data))
        self.assertEqual(manifest["programs"][mach.BUILD_DEST]["version"], self.version)
        self.assertEqual(manifest["programs"][mach.BUILD_DEST]["asset"], ASSET)
        code, out = self.mach("status")
        self.assertRegex(out, r"mach-build:\s+installed \(\.factory/bin/mach-build\)")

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
        mach.BUILD_LOCAL_BUILD = "bin/mach"  # any real file in the checkout stands in for a built mach-build
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertEqual(self.here.read_bytes(), (ti.ROOT / "bin/mach").read_bytes())
        self.assertIn("The native build station was installed from this MACH checkout's own build.", out)
        self.assertEqual(self.fetched, [])

    def test_a_release_without_it_is_one_note_and_a_successful_install(self):
        self.publish(native=False)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        note = self.note(out)
        self.assertIn("does not include it; it is published from a later release", note)
        self.assertIn("The build station runs in Python here.", note)
        self.assertNotIn("error", out.lower())
        self.assertNotIn("Run the installer again", out)  # nothing to retry

    def test_a_wrong_checksum_is_refused_and_the_rest_still_installs(self):
        self.publish(listed="0" * 64)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        self.assertIn("does not match the release's published checksum, so it was refused.", self.note(out))
        self.assertIn("The build station runs in Python here. Run the installer again to retry.", out)
        self.assertNotIn(mach.BUILD_DEST, self.manifest()["files"])
        self.assertTrue((self.project / ti.SKILL).is_file())

    def test_dry_run_downloads_and_removes_nothing(self):
        self.publish()
        self.place()
        code, out = self.mach("install", "--dry-run")
        self.assertEqual(code, 0, out)
        self.assertIn(f"Would download the native build station ({ASSET})", out)
        self.assertEqual(ti.snapshot(self.project), {mach.BUILD_DEST: program("0.1.0")})


class NeverAnOlderOneTest(NativeBase):
    """When this release's mach-build cannot be put in place, the one already here goes, with one note."""

    def installed_from(self, version):
        """Install MACH with a mach-build the record says came with `version`."""
        self.publish(program(version))
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        if version != self.version:
            manifest = self.manifest()
            manifest["programs"][mach.BUILD_DEST]["version"] = version
            (self.project / mach.MANIFEST).write_text(json.dumps(manifest))
        return self.here.read_bytes()

    def assert_removed(self, out):
        self.assertFalse(self.here.exists(), out)
        self.assertNotIn(mach.BUILD_DEST, self.manifest()["files"])
        self.assertNotIn(mach.BUILD_DEST, self.manifest().get("programs", {}))
        self.assertIn("The build station runs in Python here.", self.note(out))
        self.assertNotIn("The copy already installed was kept", out)

    def test_a_release_without_it_removes_an_earlier_one(self):
        self.installed_from("0.38.0")
        self.publish(native=False)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assert_removed(out)
        self.assertIn(f"remove   {mach.BUILD_DEST}", out)

    def test_a_failed_download_removes_an_earlier_one(self):
        self.installed_from("0.38.0")
        (self.release / ASSET).unlink()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assert_removed(out)
        self.assertIn(f"release v{self.version} does not have the file {ASSET}", out)

    def test_a_wrong_checksum_removes_an_earlier_one(self):
        self.installed_from("0.38.0")
        self.publish(program(self.version) + b"# tampered\n", listed="0" * 64)
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assert_removed(out)

    def test_a_failed_provenance_check_removes_an_earlier_one(self):
        self.installed_from("0.38.0")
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
            self.assertIn("The native build station was not installed (skipped).", self.note(out))
            self.setenv("MACH_NATIVE", None)

    def test_one_the_record_does_not_list_is_removed_too(self):
        self.publish(native=False)
        self.place()
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertFalse(self.here.exists())
        self.assertIn("The mach-build that was in .factory/bin/ was removed.", self.note(out))

    def test_the_doctors_off_file_is_left_alone_and_uninstall_removes_both(self):
        self.installed_from(self.version)
        off = self.project / mach.BUILD_OFF
        off.write_text("On 2026-12-01, /mach doctor found that it was stopped by the system.\n")
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertTrue(off.is_file())
        self.assertNotIn(mach.BUILD_OFF, self.manifest()["files"])
        code, out = self.mach("status")
        self.assertIn("switched off by /mach doctor (.factory/bin/mach-build.off); the build station runs in Python", out)
        code, out = self.mach("uninstall")
        self.assertEqual(code, 0, out)
        self.assertIn(f"remove   {mach.BUILD_DEST}", out)
        self.assertIn(f"remove   {mach.BUILD_OFF}", out)
        self.assertEqual(list(self.project.iterdir()), [], out)


class OtherMachinesTest(NativeBase):
    """Linux, an Intel Mac: MACH is Python only there, exactly as before; nothing is fetched or said."""
    system, machine = "Linux", "x86_64"

    def test_nothing_is_fetched_or_said(self):
        self.publish()
        for command in ("install", "scaffold"):
            code, out = self.mach(command)
            self.assertEqual(code, 0, out)
            self.assertNotIn("native", out.lower())
            self.assertNotIn("mach-build ", out)
        self.assertEqual([url for url in self.fetched if "mach-build" in url or "SHA256SUMS" in url], [])
        self.assertFalse(self.here.exists())
        code, out = self.mach("status")
        self.assertNotIn("mach-build:", out)
        code, out = self.mach("install", "--no-native")  # the flag is accepted and changes nothing
        self.assertEqual(code, 0, out)
        self.assertNotIn("native", out.lower())

    def test_an_intel_mac_is_the_same(self):
        mach.platform.system, mach.platform.machine = (lambda: "Darwin"), (lambda: "x86_64")
        code, out = self.mach("install")
        self.assertEqual(code, 0, out)
        self.assertNotIn("native build station", out)
        self.assertEqual([url for url in self.fetched if "mach-build" in url], [])

    def test_programs_does_not_name_it(self):
        self.mach("install")
        code, out = self.mach("programs", "--json")
        self.assertEqual(code, 0, out)
        self.assertNotIn("mach-build", [result["name"] for result in json.loads(out)["programs"]])


class ProgramsCommandTest(NativeBase):
    """`mach programs` brings mach-build to the installed release, or removes it."""

    def setUp(self):
        super().setUp()
        self.setenv("MACH_NATIVE", "skip")
        self.mach("install")
        self.setenv("MACH_NATIVE", None)

    def programs(self):
        code, out = self.mach("programs", "--only", "mach-build", "--json")
        self.assertEqual(code, 0, out)
        return json.loads(out)["programs"][0]

    def test_an_older_one_is_replaced_after_its_checksum_passes(self):
        self.place(program("0.1.0"))
        data = self.publish()
        result = self.programs()
        self.assertEqual((result["updated"], result["version"], result["problem"]), (True, self.version, None))
        self.assertEqual(self.here.read_bytes(), data)
        self.assertEqual(self.manifest()["programs"][mach.BUILD_DEST]["version"], self.version)

    def test_this_releases_one_is_kept(self):
        self.place(program(self.version))
        result = self.programs()
        self.assertEqual((result["updated"], result["problem"]), (False, None))
        self.assertEqual(self.fetched, [])

    def test_an_older_one_that_cannot_be_replaced_is_removed_with_its_record(self):
        data = self.publish()
        result = self.programs()  # installed and recorded
        self.assertTrue(result["updated"])
        self.here.write_bytes(program("0.1.0"))
        self.publish(data, listed="0" * 64)
        result = self.programs()
        self.assertFalse(result["updated"])
        self.assertIsNone(result["version"])
        self.assertIn("does not match the release's published checksum", result["problem"])
        self.assertTrue(result["problem"].endswith("The mach-build that was in .factory/bin/ was removed. The build station runs in Python here."))
        self.assertFalse(self.here.exists())
        self.assertNotIn(mach.BUILD_DEST, self.manifest()["files"])
        self.assertNotIn(mach.BUILD_DEST, self.manifest().get("programs", {}))

    def test_skipping_it_removes_it(self):
        self.place(program(self.version))
        self.setenv("MACH_NATIVE", "skip")
        result = self.programs()
        self.assertIn("MACH_NATIVE is set to skip it", result["problem"])
        self.assertFalse(self.here.exists())

    def test_a_release_without_it_says_so_in_plain_words(self):
        self.place(program("0.1.0"))
        self.publish(native=False)
        code, out = self.mach("programs", "--only", "mach-build")
        self.assertEqual(code, 0, out)
        self.assertIn("mach-build: MACH could not fetch it: MACH", out)
        self.assertIn("published from a later release. The mach-build that was in .factory/bin/ was removed. The build station runs in Python here.", out)
        self.assertFalse(self.here.exists())


class ReleaseWorkflowTest(unittest.TestCase):
    """The release builds mach-build on a macOS arm64 runner (it needs cgo), lists it in SHA256SUMS, smoke-tests it on
    macOS, attests it and publishes it, under the name the installer downloads."""

    def test_it_is_built_on_macos_listed_smoked_attested_and_published(self):
        workflow = (ti.ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        native = workflow[workflow.index("\n  native:\n"):workflow.index("\n  build:\n")]
        self.assertIn("runs-on: macos-latest", native)
        self.assertIn("cd apps/build && go vet ./... && go test ./...", native)
        self.assertIn(f'sh apps/build/build.sh "$PWD/dist/{ASSET}"', native)
        self.assertIn(f'test "$(dist/{ASSET} --version)" = "mach-build $VERSION"', native)
        self.assertIn("name: native", native)
        build = workflow[workflow.index("\n  build:\n"):workflow.index("\n  smoke:\n")]
        self.assertIn("needs: native", build)
        self.assertLess(build.index("name: native"), build.index("> SHA256SUMS"), "downloaded before SHA256SUMS is written")
        self.assertIn("mach-build-* mach-*-source.tar.gz > SHA256SUMS", build)
        self.assertIn(f"native: {ASSET} }}", workflow)  # the macOS smoke machine
        self.assertIn("said=$(\"dist/${{ matrix.native }}\" --version)", workflow)
        self.assertIn("dist/mach-build-*", workflow[workflow.index("attest-build-provenance"):])
        self.assertIn("needs: [build, smoke]", workflow)
        self.assertEqual(mach.NATIVE.builds, ("darwin-arm64",))
        self.assertIn('-ldflags "-s -w -X main.version=${VERSION:-dev}"', (ti.ROOT / "apps/build/build.sh").read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
