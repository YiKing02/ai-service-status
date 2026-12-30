#!/usr/bin/env python3
"""Package only the standalone application's corresponding open-source files."""
from pathlib import Path
import os
import sys
import tarfile

project = Path(__file__).resolve().parents[1]
destination = Path(sys.argv[1]) if len(sys.argv) > 1 else project / 'public' / 'source.tar.gz'
destination.parent.mkdir(parents=True, exist_ok=True)

ROOT_FILES = [
    'README.md',
    'LICENSE',
    'Dockerfile',
    'compose.yml',
    '.dockerignore',
    '.gitignore',
    '.env.example',
    'ops/package_source.py',
]

SKIP_DIRS = {'node_modules', 'dist', '.git', '__pycache__', 'data', 'public', '.playwright-cli', 'output'}

with tarfile.open(destination, 'w:gz') as archive:
    for name in ROOT_FILES:
        file_path = project / name
        if file_path.is_file() and not file_path.is_symlink():
            archive.add(file_path, arcname='ai-service-status/' + name)
    for name in ['backend', 'web', 'config']:
        base = project / name
        if not base.is_dir():
            continue
        for directory, subdirectories, filenames in os.walk(base, followlinks=False):
            subdirectories[:] = [
                child for child in subdirectories
                if child not in SKIP_DIRS
                and (Path(directory) / child).relative_to(project).as_posix() != 'web/service-status'
            ]
            for filename in filenames:
                if (
                    filename in ('service-status', 'pipelines.json', 'secrets.env')
                    or filename.endswith(('.env', '.tsbuildinfo', '.jsonl', '.db', '.sqlite', '.pem', '.key', '.log', '.tar.gz'))
                    or (filename.startswith('.env') and filename != '.env.example')
                    or '.bak' in filename
                ):
                    continue
                path = Path(directory) / filename
                if path.is_symlink():
                    continue
                archive.add(path, arcname='ai-service-status/' + path.relative_to(project).as_posix(), recursive=False)

with tarfile.open(destination) as archive:
    names = {member.name for member in archive.getmembers()}
    assert 'ai-service-status/web/src/service-status/index.tsx' in names
    assert not any(
        'secrets.env' in name or '/config/pipelines.json' in name or '/data/' in name or '/node_modules/' in name
        for name in names
    )
    print(f'Source package verified: {len(names)} files')
