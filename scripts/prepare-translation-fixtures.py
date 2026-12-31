"""Prepare pinned research fixtures in an isolated directory, never app data."""
import argparse
import hashlib
import json
from pathlib import Path
import tempfile
import urllib.request


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def fetch(url, dest, expected):
    if dest.exists():
        if dest.stat().st_size == expected["size"] and digest(dest) == expected["sha256"]:
            return
        raise ValueError(f"Existing fixture differs: {dest}")
    with tempfile.TemporaryDirectory(dir=dest.parent) as tmp:
        part = Path(tmp) / "download"
        h = hashlib.sha256()
        left = expected["size"]
        with urllib.request.urlopen(url, timeout=120) as src, part.open("wb") as out:
            while block := src.read(min(1024 * 1024, left + 1)):
                left -= len(block)
                if left < 0:
                    raise ValueError(f"Oversized file: {dest}")
                h.update(block)
                out.write(block)
        if left or h.hexdigest() != expected["sha256"]:
            raise ValueError(f"Unexpected model content: {dest}")
        part.rename(dest)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    manifest = json.loads(Path(__file__).with_name("translation-fixtures.json").read_text(encoding="utf8"))
    for model, spec in manifest.items():
        folder = args.output / model
        folder.mkdir(parents=True, exist_ok=True)
        for name, expected in spec["files"].items():
            url = f"https://huggingface.co/Xenova/{model}/resolve/{spec['revision']}/{name}?download=true"
            fetch(url, folder / Path(name).name, expected)
        if model.startswith("nllb-"):
            tok = json.loads((folder / "tokenizer.json").read_text(encoding="utf8"))
            vocab = tok["model"]["vocab"]
            vocab.update({token["content"]: token["id"] for token in tok["added_tokens"]})
            path = folder / "vocab.json"
            if path.exists():
                if json.loads(path.read_text(encoding="utf8")) != vocab:
                    raise ValueError("Different NLLB vocabulary already present")
            else:
                path.write_text(json.dumps(vocab, ensure_ascii=False), encoding="utf8")
        print("Verified", model)


if __name__ == "__main__":
    main()
