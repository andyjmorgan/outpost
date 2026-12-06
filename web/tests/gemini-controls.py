"""Check and capture the isolated Gemini design preview. Requires Python Playwright.

Start Vite, then run: python tests/gemini-controls.py
Pass --browser /path/to/chrome to reuse an installed Chromium binary.
"""
import argparse
import re
from pathlib import Path
from urllib.parse import urlparse

from playwright.sync_api import expect, sync_playwright


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:5173/tests/gemini-controls.html")
    parser.add_argument("--browser")
    args = parser.parse_args()
    destination = Path(__file__).resolve().parents[2] / "docs/design/gemini/controls"
    destination.mkdir(parents=True, exist_ok=True)
    errors = []
    requests = []

    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True, **({"executable_path": args.browser} if args.browser else {}))
        page = browser.new_page(viewport={"width": 1180, "height": 1000}, reduced_motion="reduce")
        page.on("pageerror", lambda error: errors.append(str(error)))
        page.on("request", lambda request: requests.append(request.url))
        page.goto(args.url)
        page.wait_for_load_state("networkidle")
        page.evaluate("document.fonts.ready")

        def capture(name):
            assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth"), "Page overflows horizontally"
            page.locator(".review-page").screenshot(path=str(destination / name), animations="disabled")

        expect(page.get_by_role("heading", name="Gemini controls")).to_be_visible()
        # A run folds without losing the individual controls when reopened.
        run = page.get_by_role("button", name="Show Gemini steps")
        run.click()
        expect(page.locator(".work-steps")).to_have_count(0)
        run.focus()
        page.keyboard.press("Enter")
        expect(page.locator(".work-steps")).to_be_visible()
        page.get_by_role("button", name=re.compile(r"^Read.*hosts.ts:24–39")).click()
        expect(page.get_by_text("Lines 24–39", exact=True)).to_be_visible()
        page.get_by_role("button", name=re.compile(r"^Read.*hosts.ts:24–39")).click()

        page.get_by_role("button", name="Before & after", exact=True).click()
        expect(page.locator(".compare-panel").first.locator("[data-tool=tool]")).to_have_count(1)
        expect(page.locator(".proposed [data-tool=read]")).to_have_count(1)
        expect(page.locator(".proposed [data-tool=file_change]")).to_have_count(1)
        page.locator(".compare-panel").first.get_by_role("button", name="edit_file").click()
        page.locator(".proposed [data-shape=file_change] button").click()
        capture("comparison-dark.png")
        page.get_by_role("button", name="Use light theme").click()
        capture("comparison-light.png")

        page.get_by_role("button", name="Icons", exact=True).click()
        capture("icons-light.png")
        page.get_by_role("button", name="Use dark theme").click()
        capture("icons-dark.png")

        page.get_by_role("button", name="Conversation", exact=True).click()
        page.get_by_label("Conversation state").select_option("completed")
        expect(page.get_by_role("button", name=re.compile(r"^Plan.*3 of 3 done"))).to_be_visible()
        page.locator("[data-shape=file_change] button").click()
        page.locator("[data-shape=command] button").click()
        expect(page.get_by_text("Tests 12 passed (12)", exact=False)).to_be_visible()
        capture("conversation-desktop.png")

        page.set_viewport_size({"width": 390, "height": 844})
        page.get_by_label("Conversation state").select_option("working")
        page.locator("[data-shape=command] button").click()
        capture("conversation-phone-dark.png")
        page.get_by_role("button", name="Use light theme").click()
        capture("conversation-phone-light.png")
        page.get_by_label("Conversation state").select_option("failed")
        page.locator("[data-shape=command] button").click()
        expect(page.get_by_text("Exit code 1", exact=True)).to_be_visible()
        capture("failed-phone.png")

        # Narrower phones, all views, both themes; no off-screen page content.
        for width in [320, 375, 768]:
            page.set_viewport_size({"width": width, "height": 844})
            for theme in ["dark", "light"]:
                page.get_by_role("button", name=f"Use {theme} theme").click()
                for view in ["Conversation", "Before & after", "Icons"]:
                    page.get_by_role("button", name=view, exact=True).click()
                    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth"), (width, view, theme)
        assert not errors, errors
        assert all(urlparse(url).netloc == urlparse(args.url).netloc for url in requests if url.startswith("http")), "Preview fetched an external resource"
        assert not any("/api/" in url for url in requests), "Preview contacted the backend"
        browser.close()
    print("Passed: expansion, keyboard input, state changes, theme switching, narrow layouts, no backend calls or page errors.")
    print(f"Screenshots: {destination}")


if __name__ == "__main__":
    main()
