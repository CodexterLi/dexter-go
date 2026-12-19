#!/usr/bin/env python3
"""Create a service that stands on its own, for a repository that is not this one.

    make standalone-service NAME=indexer DIR=~/code/other/services/indexer
    make standalone-service NAME=indexer DIR=... MODULE=github.com/acme/other/services/indexer WITH="infra/database"
    make standalone-package DIR=~/code/other/services/indexer WITH="infra/database auth/jwt"

`make new-service` adds a service to this workspace, where it imports the
shared packages under pkg/. A repository of its own has no such packages, so
this builds the same skeleton as one Go module that carries a copy of the
shared packages it uses:

    DIR/
    ├── cmd/server/        entry point
    ├── internal/          the layers, the assembly, the router and its tests
    ├── pkg/               the shared packages the service imports, copied
    ├── config/            configuration
    ├── go.mod             module MODULE
    └── README.md, AGENTS.md, CLAUDE.md, Makefile, Dockerfile

The skeleton is whatever scripts/new-service.sh writes: there is one
definition of it. WITH names more shared packages to carry (paths under
pkg/, e.g. infra/database); `standalone-package` adds them to a service that
already exists.

DIR is usually inside another repository. Nothing outside DIR is touched: no
git repository is started and no go.work is edited; the report says what the
host repository may want.

Standard library only.
"""

from __future__ import annotations

import argparse
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
TEMPLATES = Path(__file__).resolve().parent / "standalone"
NAME_FORM = re.compile(r"^[a-z][a-z0-9]*(-[a-z0-9]+)*$")
# The Go toolchain must not pick up a go.work above DIR: the service is a
# module of its own whether or not the host repository has a workspace. And
# checking it must not reach for a database: the tests that need one skip
# without this variable.
GO_ENV = {key: value for key, value in os.environ.items() if key != "TEST_DATABASE_URL"}
GO_ENV.update(GOWORK="off", GOFLAGS="-mod=mod")


def fail(message: str) -> None:
    sys.exit(f"standalone-service: {message}")


def run(command: list[str], cwd: Path, env: dict[str, str] | None = None) -> str:
    """Run a command and return its output; a failure ends the run with it."""
    done = subprocess.run(command, cwd=cwd, env=env, capture_output=True, text=True)
    if done.returncode != 0:
        fail(f"`{' '.join(command)}` failed in {cwd}:\n{done.stdout}{done.stderr}")
    return done.stdout


def module_line(go_mod: Path) -> str:
    """The module path a go.mod declares."""
    for line in go_mod.read_text(encoding="utf-8").splitlines():
        if line.startswith("module "):
            return line.removeprefix("module ").strip()
    fail(f"{go_mod} names no module")
    raise AssertionError  # fail does not return


class Scaffold:
    """What the generator needs to know about this workspace."""

    def __init__(self) -> None:
        self.pkg_module = module_line(ROOT / "pkg" / "go.mod")  # <prefix>/pkg
        self.prefix = self.pkg_module.removesuffix("/pkg")
        self.go_mod = (ROOT / "pkg" / "go.mod").read_text(encoding="utf-8")

    def service_module(self, name: str) -> str:
        """The module path new-service.sh gives a service of this workspace."""
        return f"{self.prefix}/services/{name}"

    def closure(self, packages: set[str]) -> list[str]:
        """The shared packages the given ones need, themselves included, tests counted."""
        if not packages:
            return []
        listed = run(["go", "list", "-deps", "-test", *sorted(packages)], ROOT / "pkg")
        needed = set()
        for line in listed.splitlines():
            # "pkg [pkg.test]" and "pkg.test" are the test variants of a package.
            path = line.split(" ")[0].removesuffix(".test").removesuffix("_test")
            if path.startswith(self.pkg_module + "/") and any(self.package_dir(path).glob("*.go")):
                needed.add(path)
        return sorted(needed)

    def package_dir(self, package: str) -> Path:
        return ROOT / "pkg" / package.removeprefix(self.pkg_module).lstrip("/")

    def named(self, with_packages: list[str]) -> set[str]:
        """The import paths of the packages WITH names."""
        packages = set()
        for name in with_packages:
            path = f"{self.pkg_module}/{name.strip('/')}"
            if not any(self.package_dir(path).glob("*.go")):
                fail(f"WITH: pkg/{name} is not a package of this scaffold")
            packages.add(path)
        return packages


def imports_of(directory: Path, scaffold: Scaffold) -> set[str]:
    """The shared packages the Go files under a directory import."""
    pattern = re.compile(rf'"({re.escape(scaffold.pkg_module)}(?:/[A-Za-z0-9_/.-]+)?)"')
    found: set[str] = set()
    for path in directory.rglob("*.go"):
        found.update(pattern.findall(path.read_text(encoding="utf-8")))
    return found


def copy_packages(packages: list[str], target: Path, scaffold: Scaffold) -> list[Path]:
    """Copy shared packages into target/pkg, skipping the ones already there."""
    tracked = run(["git", "ls-files", "-co", "--exclude-standard", "-z", "pkg"], ROOT).split("\0")
    copied = []
    for package in packages:
        source = scaffold.package_dir(package)
        relative = source.relative_to(ROOT)
        destination = target / relative
        if destination.exists():
            continue
        for name in tracked:
            path = Path(name)
            # The package's own files, and its testdata; not its sub-packages.
            inside = path.parent == relative or (relative in path.parents and "testdata" in path.parts)
            if name and inside and (ROOT / path).is_file():
                (target / path).parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(ROOT / path, target / path)
                copied.append(target / path)
    return copied


def rewrite(files: list[Path], scaffold: Scaffold, module: str, name: str | None = None) -> None:
    """Point the imports at the service's own module. name is the service the
    skeleton was written for, when the files include it."""
    edge = r"(?<![A-Za-z0-9_./-])"
    shared = re.compile(edge + re.escape(scaffold.pkg_module) + r"\b")
    service = re.compile(edge + re.escape(scaffold.service_module(name)) + r"\b") if name else None
    for path in files:
        try:
            text = path.read_text(encoding="utf-8")
        except UnicodeDecodeError:
            continue
        changed = service.sub(module, text) if service else text
        changed = shared.sub(module + "/pkg", changed)
        if changed != text:
            path.write_text(changed, encoding="utf-8")


def requires_of(go_mod: str) -> list[str]:
    """The lines inside the require blocks of a go.mod."""
    lines, inside = [], False
    for line in go_mod.splitlines():
        if line.startswith("require ("):
            inside = True
        elif inside and line.startswith(")"):
            inside = False
        elif inside and line.strip():
            lines.append(line.strip())
    return lines


def write_go_mod(target: Path, module: str, scaffold: Scaffold) -> None:
    """Start from the versions the shared packages are built with; tidy drops the rest."""
    go_version = re.search(r"(?m)^go (\S+)$", scaffold.go_mod)
    requires = "\n".join("\t" + line for line in requires_of(scaffold.go_mod))
    version = go_version.group(1) if go_version else "1.27"
    (target / "go.mod").write_text(f"module {module}\n\ngo {version}\n\nrequire (\n{requires}\n)\n", encoding="utf-8")
    shutil.copy2(ROOT / "pkg" / "go.sum", target / "go.sum")


def merge_requires(target: Path, scaffold: Scaffold) -> None:
    """Add the scaffold's versions of modules the service's go.mod does not name yet."""
    go_mod = (target / "go.mod").read_text(encoding="utf-8")
    known = {line.split()[0] for line in requires_of(go_mod)}
    missing = [line for line in requires_of(scaffold.go_mod) if line.split()[0] not in known]
    if missing:
        block = "\nrequire (\n" + "\n".join("\t" + line for line in missing) + "\n)\n"
        (target / "go.mod").write_text(go_mod.rstrip("\n") + "\n" + block, encoding="utf-8")


def verify(target: Path) -> None:
    """The service has to build and pass its tests where it stands."""
    run(["go", "mod", "tidy"], target, GO_ENV)
    run(["gofmt", "-w", "."], target)
    run(["go", "build", "./..."], target, GO_ENV)
    run(["go", "vet", "./..."], target, GO_ENV)
    run(["go", "test", "./..."], target, GO_ENV)


def default_module(target: Path, name: str) -> str:
    """Under a Go module, the service continues its path; elsewhere it is named after itself."""
    for parent in target.parents:
        if (parent / "go.mod").is_file():
            return f"{module_line(parent / 'go.mod')}/{target.relative_to(parent).as_posix()}"
    return name


def workspace_above(target: Path) -> Path | None:
    for parent in target.parents:
        if (parent / "go.work").is_file():
            return parent
    return None


def render(template: str, values: dict[str, str]) -> str:
    text = (TEMPLATES / template).read_text(encoding="utf-8")
    for key, value in values.items():
        text = text.replace("{{" + key + "}}", value)
    return text


def carried(target: Path) -> list[str]:
    """The shared packages a service carries, as paths under pkg/."""
    return sorted({path.parent.relative_to(target / "pkg").as_posix() for path in (target / "pkg").rglob("*.go")})


def write_documents(target: Path, name: str, module: str) -> None:
    packages = "\n".join(f"- `pkg/{package}`" for package in carried(target))
    title = " ".join(part.capitalize() for part in name.split("-"))
    values = {"name": name, "title": title, "module": module, "packages": packages}
    # The rules are written once, in AGENTS.md: Claude Code reads CLAUDE.md, which imports it.
    (target / "AGENTS.md").write_text(render("AGENTS.md.tmpl", values), encoding="utf-8")
    (target / "CLAUDE.md").write_text("@AGENTS.md\n", encoding="utf-8")
    (target / "README.md").write_text(render("README.md.tmpl", values), encoding="utf-8")
    (target / "Dockerfile").write_text(render("Dockerfile.tmpl", values), encoding="utf-8")
    (target / ".gitignore").write_text("bin/\ntmp/\n", encoding="utf-8")


def loosen_config(target: Path) -> None:
    """The skeleton's token settings speak of this workspace's api service; here there is none."""
    path = target / "config" / "config.yaml"
    text = path.read_text(encoding="utf-8")
    block = re.compile(r"(?ms)^jwt:\n.*?(?=^\S)")
    replacement = (
        "jwt:\n"
        "  # This service does not issue tokens. To verify the ones another service issues, set that\n"
        "  # service's issuer and list its public key.\n"
        '  issuer: ""\n'
        "  trusted_public_keys: []\n"
    )
    path.write_text(block.sub(replacement, text, count=1), encoding="utf-8")


def create(args: argparse.Namespace) -> None:
    if not NAME_FORM.match(args.name):
        fail(f"{args.name!r} is not a usable name: lower-case words joined by hyphens, e.g. indexer or order-service")
    target = Path(args.dir).expanduser().resolve()
    if target == ROOT or ROOT in target.parents:
        fail("a service of this workspace is `make new-service`; DIR is for another repository")
    if target.exists() and any(target.iterdir()):
        fail(f"{target} exists and is not empty")
    if not target.parent.is_dir():
        fail(f"{target.parent} does not exist: create the service inside a directory that does")

    scaffold = Scaffold()
    module = (args.module or default_module(target, args.name)).rstrip("/")
    existed = target.exists()
    try:
        # 1. The skeleton, as new-service.sh writes it.
        with tempfile.TemporaryDirectory() as work:
            skeleton = Path(work) / args.name
            run(
                ["bash", str(ROOT / "scripts" / "new-service.sh"), args.name],
                ROOT,
                {**os.environ, "NEW_SERVICE_DIR": str(skeleton)},
            )
            (skeleton / "go.mod").unlink()
            shutil.copytree(skeleton, target, dirs_exist_ok=True)

        # 2. The shared packages it imports, and the ones asked for.
        wanted = imports_of(target, scaffold) | scaffold.named(args.with_packages)
        copy_packages(scaffold.closure(wanted), target, scaffold)

        # 3. One module: its own path, its own requirements, its own documents.
        rewrite([path for path in target.rglob("*") if path.is_file()], scaffold, module, args.name)
        write_go_mod(target, module, scaffold)
        loosen_config(target)
        verify(target)
        write_documents(target, args.name, module)
    except BaseException:
        # Nothing half-made is left behind in somebody else's repository.
        if existed:
            for child in target.iterdir():
                shutil.rmtree(child) if child.is_dir() else child.unlink()
        else:
            shutil.rmtree(target, ignore_errors=True)
        raise

    report(target, args.name, module)


def add(args: argparse.Namespace) -> None:
    target = Path(args.dir).expanduser().resolve()
    if not (target / "go.mod").is_file() or not (target / "pkg").is_dir():
        fail(f"{target} is not a standalone service: it has no go.mod and pkg/")
    if not args.with_packages:
        fail('WITH names the shared packages to add, e.g. WITH="infra/database"')

    scaffold = Scaffold()
    module = module_line(target / "go.mod")
    copied = copy_packages(scaffold.closure(scaffold.named(args.with_packages)), target, scaffold)
    if not copied:
        print("Nothing to add: the service already carries those packages.")
        return
    try:
        # Only what was just copied still names the scaffold's module.
        rewrite(copied, scaffold, module)
        merge_requires(target, scaffold)
        verify(target)
    except BaseException:
        for path in copied:
            path.unlink(missing_ok=True)
        raise

    added = sorted({path.parent.relative_to(target).as_posix() for path in copied if path.suffix == ".go"})
    print(f"Added to {target}:")
    for package in added:
        print(f"  {package}")
    print(
        "\nThe service builds and its tests pass. Nothing imports the new packages yet:\n"
        "construct what they provide in internal/bootstrap/assemble.go and pass it on.\n"
        "The list of carried packages in AGENTS.md and README.md is yours to update."
    )


def report(target: Path, name: str, module: str) -> None:
    print(f"Service {name} is in {target}")
    print(f"  Go module: {module}")
    print("  It carries: " + ", ".join("pkg/" + package for package in carried(target)))
    print("  It builds and its tests pass (go build, go vet, go test, with GOWORK=off).")
    print("\nNothing outside that directory was touched. What the repository around it may want:")
    workspace = workspace_above(target)
    if workspace is not None:
        relative = target.relative_to(workspace).as_posix()
        print(f"  - it has a go.work ({workspace / 'go.work'}): `go work use ./{relative}` adds the service to it")
    print("  - its Makefile, compose file and CI know nothing of the service yet: wire it in the way")
    print("    the services next to it are wired in")
    print("\nIn the service itself:")
    print("  - README.md, AGENTS.md: say what the service is for (the line marked TODO)")
    print("  - config/config.yaml: port, database name, log format")
    print("  - pkg/core/errors: the error domain is still the one of the scaffold; AGENTS.md says how to change it")
    print("  - make dev   (http://localhost:8080/health, /api/v1/ping)")


def main() -> None:
    parser = argparse.ArgumentParser(description="Create a service that stands on its own, for another repository.")
    commands = parser.add_subparsers(dest="command", required=True)

    new = commands.add_parser("new", help="create the service")
    new.add_argument("--name", required=True, help="service name: lower-case words joined by hyphens")
    new.add_argument("--dir", required=True, help="where to create it; must not exist yet, or be empty")
    new.add_argument("--module", help="Go module path (default: continues the module DIR is in, or the name)")
    new.add_argument(
        "--with", dest="with_packages", default="", help="more shared packages to carry, e.g. 'infra/database'"
    )
    new.set_defaults(action=create)

    more = commands.add_parser("add", help="add shared packages to a service created earlier")
    more.add_argument("--dir", required=True, help="the service")
    more.add_argument(
        "--with", dest="with_packages", default="", help="shared packages to add, e.g. 'infra/database auth/jwt'"
    )
    more.set_defaults(action=add)

    args = parser.parse_args()
    args.with_packages = args.with_packages.split()
    args.action(args)


if __name__ == "__main__":
    main()
