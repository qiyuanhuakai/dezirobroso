"""Verify and exercise the pinned Inochi2D Creator compatibility fixtures.

Aka and Midori, design and rigging by seagetch, CC BY 4.0.
https://github.com/Inochi2D/example-models
https://creativecommons.org/licenses/by/4.0/
The downloaded projects remain unmodified and are not bundled with releases.
"""
import argparse
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import urllib.request

PIN = "cd95dd00ddff63b1f7d2b84a19914c3c70d05945"
SAMPLES = {
    "Aka": (17731911, "dbf82ffb86d1c761bca883ad37ec1c47487a447f8104290b459ce60aaee81e0f"),
    "Midori": (20585829, "bfa33997dad3b7b94bca3a0dc61241fd5f2464ed9e3d28381bafc8ad5fcc870a"),
}


def verify(path, size, digest):
    if path.stat().st_size != size or hashlib.sha256(path.read_bytes()).hexdigest() != digest:
        raise ValueError(f"Expected unmodified {path.name} from {PIN}. Check for a Git LFS pointer or incomplete file.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("samples", type=Path)
    parser.add_argument("--runtime", type=Path, required=True)
    parser.add_argument("--fetch", action="store_true", help="Download missing files from the upstream project")
    args = parser.parse_args()
    directory = args.samples.resolve()
    runtime = args.runtime.resolve(strict=True)
    if args.fetch:
        directory.mkdir(parents=True, exist_ok=True)
    for name, (size, digest) in SAMPLES.items():
        path = directory / (name + ".inx")
        if args.fetch and not path.exists():
            url = f"https://media.githubusercontent.com/media/Inochi2D/example-models/{PIN}/{name}.inx"
            with tempfile.TemporaryDirectory(dir=directory) as temp:
                staged = Path(temp) / path.name
                with urllib.request.urlopen(url, timeout=180) as response, staged.open("xb") as dst:
                    while dst.tell() <= size:
                        chunk = response.read(256 * 1024)
                        if not chunk:
                            break
                        dst.write(chunk)
                verify(staged, size, digest)
                os.link(staged, path)
        verify(path, size, digest)
        print(f"{name} · seagetch · CC BY 4.0 · {digest}", flush=True)
    subprocess.run(["go", "test", "-v", "-count=1", "-run", "^TestOfficialCreatorProjects$", "./internal/petimport"],
                   cwd=Path(__file__).resolve().parents[1], check=True,
                   env={**os.environ, "DEZIROBROSO_INOCHI_RUNTIME": str(runtime),
                        "DEZIROBROSO_TEST_CREATOR_MODELS": str(directory)})


if __name__ == "__main__":
    main()
