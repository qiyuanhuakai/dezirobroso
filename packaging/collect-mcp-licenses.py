"""Collect notices from the bundled Python runtime and wheels."""

from importlib.metadata import distributions
from pathlib import Path
import shutil
import sys


def main(destination):
    runtime_license = Path(sys.base_prefix) / "LICENSE.txt"
    destination.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(runtime_license, destination / "Python-LICENSE.txt")
    for distribution in distributions():
        identity = f"{distribution.metadata['Name']}-{distribution.version}"
        for file in distribution.files or ():
            if file.name.lower().startswith(("license", "licence", "copying", "notice", "third-party")):
                if ".." in file.parts or file.is_absolute():
                    continue
                source = distribution.locate_file(file)
                if source.is_file():
                    target = destination / identity / file
                    target.parent.mkdir(parents=True, exist_ok=True)
                    shutil.copyfile(source, target)


if __name__ == "__main__":
    main(Path(sys.argv[1]))
