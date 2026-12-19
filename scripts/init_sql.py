#!/usr/bin/env python3
"""Apply raw SQL migrations from the migrations directory using psql."""

from __future__ import annotations

import argparse
import os
import shutil
import subprocess
import sys
from pathlib import Path


ROOT_DIR = Path(__file__).resolve().parents[1]
DEFAULT_MIGRATIONS_DIR = ROOT_DIR / "migrations"


def migration_files(migrations_dir: Path) -> list[Path]:
    if not migrations_dir.exists():
        raise FileNotFoundError(f"Migrations directory does not exist: {migrations_dir}")

    files = sorted(path for path in migrations_dir.glob("*.sql") if path.is_file())
    if not files:
        raise FileNotFoundError(f"No SQL files in migrations directory: {migrations_dir}")

    return files


def build_psql_base_command(args: argparse.Namespace) -> tuple[list[str], dict[str, str]]:
    psql = shutil.which("psql")
    if psql is None and not args.dry_run:
        raise RuntimeError("psql not found; please install the PostgreSQL client first")
    psql = psql or "psql"

    env = os.environ.copy()
    database_url = args.database_url or env.get("DATABASE_URL")
    if database_url:
        return [psql, database_url], env

    host = args.host or env.get("DB_HOST", "localhost")
    port = args.port or env.get("DB_PORT", "5432")
    user = args.user or env.get("DB_USER", "postgres")
    database = args.database or env.get("DB_NAME", "dexter_db")
    password = args.password or env.get("DB_PASSWORD")

    if password:
        env["PGPASSWORD"] = password

    return [
        psql,
        "--host",
        host,
        "--port",
        str(port),
        "--username",
        user,
        "--dbname",
        database,
    ], env


def apply_migration(base_cmd: list[str], env: dict[str, str], path: Path, dry_run: bool) -> None:
    display_path = path.relative_to(ROOT_DIR) if path.is_relative_to(ROOT_DIR) else path
    print(f"→ Applying {display_path}")

    cmd = [*base_cmd, "--set", "ON_ERROR_STOP=1", "--file", str(path)]
    if dry_run:
        print("  " + " ".join(cmd))
        return

    subprocess.run(cmd, cwd=ROOT_DIR, env=env, check=True)


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Run migrations/*.sql to initialize the database")
    parser.add_argument("--migrations-dir", default=str(DEFAULT_MIGRATIONS_DIR), help="SQL migrations directory")
    parser.add_argument("--database-url", help="PostgreSQL connection string; takes precedence over DB_*")
    parser.add_argument("--host", help="database host; defaults to DB_HOST or localhost")
    parser.add_argument("--port", help="database port; defaults to DB_PORT or 5432")
    parser.add_argument("--user", help="database user; defaults to DB_USER or postgres")
    parser.add_argument("--password", help="database password; defaults to DB_PASSWORD")
    parser.add_argument("--database", help="database name; defaults to DB_NAME or dexter_db")
    parser.add_argument("--dry-run", action="store_true", help="only print the commands that would run")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    migrations_dir = Path(args.migrations_dir).resolve()

    try:
        files = migration_files(migrations_dir)
        base_cmd, env = build_psql_base_command(args)
        for path in files:
            apply_migration(base_cmd, env, path, args.dry_run)
    except subprocess.CalledProcessError as exc:
        print(f"Database initialization failed, exit code: {exc.returncode}", file=sys.stderr)
        return exc.returncode
    except Exception as exc:
        print(f"Database initialization failed: {exc}", file=sys.stderr)
        return 1

    print("Database SQL initialization complete")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
