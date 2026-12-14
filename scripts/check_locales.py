from pathlib import Path
import json
import re


def unique(pairs):
    data = dict(pairs)
    if len(data) != len(pairs):
        raise ValueError("Duplicate translation key")
    return data


def main():
    path = Path(__file__).resolve().parents[1] / "frontend/src/lib/locales"
    locales = {p.stem: json.loads(p.read_text(encoding="utf-8"), object_pairs_hook=unique)
               for p in path.glob("*.json")}
    if set(locales) != {"ru", "en", "es", "de", "fr", "pt-BR"}:
        raise ValueError("Unexpected locale set")
    for lang, messages in locales.items():
        missing = messages.keys() ^ locales["en"].keys()
        if missing:
            raise ValueError(f"{lang}: different keys {missing}")
        for key, value in messages.items():
            tokens = r"\{\w+\}"
            expected = sorted(re.findall(tokens, locales["en"][key]))
            if not value.strip() or sorted(re.findall(tokens, value)) != expected:
                raise ValueError(f"{lang}: invalid translation for {key}")
    print(f"{len(locales)} locales, {len(locales['en'])} messages each")


if __name__ == "__main__":
    main()
