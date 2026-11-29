"""Guards for the GitHub Pages site served from docs/."""

from html.parser import HTMLParser
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parent.parent
DOCS = ROOT / "docs"
REPO = "https://github.com/Connor-Ryan-1998/keiryo"
TEMPLATES = [DOCS / "index.html", DOCS / "_layouts" / "default.html"]


class _LinkParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.links: list[tuple[str, str, str]] = []
        self.images: list[dict[str, str | None]] = []

    def handle_starttag(self, tag, attrs):
        for attr, value in attrs:
            if attr in ("href", "src", "content") and value is not None:
                self.links.append((tag, attr, value))
        if tag == "img":
            self.images.append(dict(attrs))


def parse_links(html: str) -> list[tuple[str, str, str]]:
    """Return (tag, attr, value) for every href/src/content attribute."""
    parser = _LinkParser()
    parser.feed(html)
    return parser.links


def parse_images(html: str) -> list[dict[str, str | None]]:
    parser = _LinkParser()
    parser.feed(html)
    return parser.images


class SiteTests(unittest.TestCase):
    def test_config_publishes_under_keiryo(self):
        cfg = (DOCS / "_config.yml").read_text()
        self.assertIn("baseurl: /keiryo", cfg)
        self.assertIn("url: https://connor-ryan-1998.github.io", cfg)
        self.assertIn("jekyll-relative-links", cfg)
        self.assertRegex(cfg, r"exclude:[\s\S]*superpowers")

    def test_no_root_absolute_paths(self):
        for f in TEMPLATES:
            for tag, attr, val in parse_links(f.read_text()):
                if attr in ("href", "src"):
                    self.assertFalse(
                        val.startswith("/"), f"{f.name}: {tag} {attr}={val}"
                    )

    def test_no_external_assets(self):
        for f in TEMPLATES:
            for tag, attr, val in parse_links(f.read_text()):
                if tag in ("script", "img") or (tag == "link" and attr == "href"):
                    self.assertNotRegex(
                        val, r"^(https?:)?//", f"{f.name}: external {tag} {val}"
                    )

    def test_relative_targets_exist(self):
        for _tag, attr, val in parse_links((DOCS / "index.html").read_text()):
            if attr not in ("href", "src") or re.match(r"^([a-z]+:|#|\{\{)", val):
                continue
            target = DOCS / val.split("#")[0]
            if target.suffix == ".html" and not target.exists():
                target = target.with_suffix(".md")
            self.assertTrue(target.exists(), f"missing {val}")

    def test_images_have_alt(self):
        images = parse_images((DOCS / "index.html").read_text())
        self.assertGreaterEqual(len(images), 5)
        for img in images:
            self.assertTrue((img.get("alt") or "").strip(), f"no alt: {img}")
        screenshots = [i for i in images if "images/" in (i.get("src") or "")]
        self.assertNotEqual(screenshots[0].get("loading"), "lazy", "hero is eager")
        for img in screenshots[1:]:
            self.assertEqual(img.get("loading"), "lazy", img.get("src"))

    def test_landing_sections(self):
        html = (DOCS / "index.html").read_text()
        for anchor in ['id="why"', 'id="features"', 'id="screenshots"', 'id="quickstart"']:
            self.assertIn(anchor, html)
        for link in [
            REPO,
            f"{REPO}/releases",
            f"{REPO}/pkgs/container/keiryo",
            "reference.html",
        ]:
            self.assertIn(f'href="{link}"', html)
        self.assertIn("docker compose up -d", html)

    def test_comparison_table_scrolls(self):
        html = (DOCS / "index.html").read_text()
        self.assertRegex(html, r'<div class="table-scroll"[^>]*>\s*<table')
        css = (DOCS / "assets" / "site.css").read_text()
        self.assertRegex(css, r"\.table-scroll\s*\{[^}]*overflow-x:\s*auto")

    def test_prose_inline_code_wraps(self):
        # reference.md has long inline JSON that otherwise widens phone layouts.
        css = (DOCS / "assets" / "site.css").read_text()
        self.assertRegex(
            css, r"\.prose :not\(pre\) > code\s*\{[^}]*overflow-wrap:\s*anywhere"
        )

    def test_social_meta_absolute(self):
        layout = (DOCS / "_layouts" / "default.html").read_text()
        self.assertIn('name="viewport"', layout)
        self.assertIn('property="og:image"', layout)
        self.assertIn("'images/social-preview.png' | absolute_url", layout)
        self.assertIn('name="twitter:card" content="summary_large_image"', layout)

    def test_logo_matches_app(self):
        for name in ["keiryo.svg", "keiryo-32.png"]:
            self.assertEqual(
                (DOCS / "assets" / name).read_bytes(),
                (ROOT / "internal" / "hub" / "static" / name).read_bytes(),
                name,
            )


class MarkdownTests(unittest.TestCase):
    def test_markdown_has_no_parent_links(self):
        for md in DOCS.glob("*.md"):
            self.assertNotRegex(md.read_text(), r"\]\(\.\./", md.name)

    def test_markdown_has_h1(self):
        # jekyll-titles-from-headings derives page titles from the first H1.
        for md in DOCS.glob("*.md"):
            self.assertRegex(md.read_text(), r"\A# \S", md.name)


if __name__ == "__main__":
    unittest.main()
