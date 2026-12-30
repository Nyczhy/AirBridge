"""Browser integration against two real sockets. Uses temporary state, never a production database."""

import argparse
import hashlib
import io
import os
import shutil
import subprocess
import tempfile
from pathlib import Path

import zxingcpp
from PIL import Image
from playwright.sync_api import expect, sync_playwright

expect.set_options(timeout=25000)
parser = argparse.ArgumentParser()
parser.add_argument("binary", type=Path)
parser.add_argument("--shots", type=Path)
parser.add_argument("--port", default="18765")
parser.add_argument(
    "--desktop-ui",
    action="store_true",
    help="Exercise the embedded window UI hints in Chromium",
)
args = parser.parse_args()
if args.shots:
    args.shots.mkdir(parents=True, exist_ok=True)


def shot(page, name):
    page.mouse.move(0, 0)
    page.wait_for_timeout(450)
    assert page.evaluate("document.documentElement.scrollWidth<=innerWidth"), name
    if args.shots:
        page.screenshot(
            path=args.shots / (name + ".png"),
            full_page=page.viewport_size["width"] > 800,
        )


def fetch_file(page, name, source):
    row = page.locator("#log .row").filter(has_text=name)
    with page.expect_download() as event:
        row.get_by_text("下载").click()
    download = event.value
    assert download.suggested_filename == name, download.suggested_filename
    assert (
        hashlib.sha256(download.path().read_bytes()).digest()
        == hashlib.sha256(source).digest()
    )


def run(host_url, address, folder):
    errors = []
    with sync_playwright() as pw:
        browser = pw.chromium.launch(
            executable_path=shutil.which("chromium"), args=["--no-proxy-server"]
        )
        print("Chromium", browser.version, flush=True)
        desktop = browser.new_context(viewport={"width": 1440, "height": 960})
        phone = browser.new_context(
            viewport={"width": 390, "height": 844},
            is_mobile=True,
            has_touch=True,
            user_agent="Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148",
        )
        if args.desktop_ui:
            desktop.add_init_script("window.airBridgeDesktop = true;")
        host, peer = desktop.new_page(), phone.new_page()
        for page in (host, peer):
            page.set_default_timeout(25000)
            page.on("pageerror", lambda err: errors.append(err.stack or str(err)))
        try:
            host.goto(host_url)
            expect(host.locator("main")).to_be_visible()
            assert "#host" not in host.url
            shot(host, "start")
            host.click("#add")
            code = host.locator("#pairCode").inner_text()
            assert code.isdigit() and len(code) == 6
            qr = host.locator(".qr").screenshot()
            assert zxingcpp.read_barcode(Image.open(io.BytesIO(qr))).text == address
            shot(host, "pair")
            expect(host.locator("#lanCheck")).to_contain_text("尚未收到")
            if args.desktop_ui:
                expect(host.locator("#lanCheck")).to_contain_text("开始菜单")
            peer.goto(address)
            expect(host.locator("#lanCheck")).to_contain_text("已收到")
            peer.fill("#nickname", "林的 iPhone")
            peer.fill("#pin", code)
            peer.click("#loginForm button")
            expect(peer.locator("main")).to_be_visible()
            expect(host.locator("dialog")).not_to_be_visible()
            expect(host.locator("#target")).to_contain_text("林的 iPhone")
            assert not desktop.cookies(address) and not phone.cookies(host.url)
            print("PASS QR decode, isolated sessions, pairing", flush=True)
            host.click("#settings")
            if args.desktop_ui:
                expect(host.locator("dialog")).to_contain_text("最小化")
            host.fill("#dir", str(folder))
            host.click("#saveDir")
            expect(host.locator("dialog")).not_to_be_visible()
            img = os.urandom(2390081)
            video = os.urandom(5643241)
            image_path = folder.parent / "海边日落.jpg"
            movie_path = folder.parent / "旅行片段.mov"
            image_path.write_bytes(img)
            movie_path.write_bytes(video)
            with peer.expect_file_chooser() as fc:
                peer.click("#album")
            fc.value.set_files([str(image_path), str(movie_path)])
            fetch_file(host, "海边日落.jpg", img)
            fetch_file(host, "旅行片段.mov", video)
            assert next(folder.glob("*_海边日落.jpg")).read_bytes() == img
            host.click('[data-mode="text"]')
            message = "https://example.org/photo?a=1&b=2"
            host.fill("#message", message)
            host.click("#sendText")
            peer.locator("#log .row").filter(has_text="example").get_by_text(
                "查看"
            ).click()
            expect(peer.locator("#copyArea")).to_have_value(message)
            peer.click("#copyNow")
            peer.click("#close")
            host.click('[data-mode="file"]')
            print(
                "PASS album multi-select, directory, URL, copy UI, peer to host byte match",
                flush=True,
            )
            payload = os.urandom(9 * 1024 * 1024 + 1)
            sample = folder.parent / "项目资料.zip"
            sample.write_bytes(payload)
            # Reject every second-chunk request until the page is reloaded.
            blocked = "**/chunk?offset=4194304"
            host.route(blocked, lambda route: route.abort())
            with host.expect_file_chooser() as picker:
                host.click("#choose")
            # Synchronize with the actual failed network request, not a transient UI label.
            with host.expect_event(
                "requestfailed",
                predicate=lambda request: "offset=4194304" in request.url,
                timeout=90000,
            ):
                picker.value.set_files(str(sample))
            host.get_by_text("暂停", exact=True).click()
            expect(host.locator("#queue")).to_contain_text("已暂停")
            shot(host, "paused")
            host.reload()
            host.unroute(blocked)
            expect(host.locator("#queue")).to_contain_text("重选文件续传")
            sample.write_bytes(b"!" * len(payload))
            with host.expect_file_chooser() as picker:
                host.get_by_text("续传", exact=True).click()
            picker.value.set_files(str(sample))
            expect(host.locator("#toast")).to_contain_text("文件内容不一致")
            sample.write_bytes(payload)
            with host.expect_file_chooser() as picker:
                host.get_by_text("续传", exact=True).click()
            with host.expect_response(
                lambda r: "offset=4194304" in r.url and r.status == 200
            ):
                picker.value.set_files(str(sample))
            fetch_file(peer, sample.name, payload)
            print(
                "PASS network abort, pause, reload, wrong file rejection, resume at 4194304, host to peer byte match",
                flush=True,
            )
            host.evaluate("window.scrollTo(0,0)")
            peer.evaluate("window.scrollTo(0,0)")
            shot(host, "desktop")
            shot(peer, "mobile")
            peer.click("nav [data-tab=records]")
            expect(peer.locator("#filter")).to_be_visible()
            shot(peer, "records")
            peer.click("nav [data-tab=devices]")
            expect(peer.locator("#devicesPage")).to_be_visible()
            expect(peer.locator("#self")).to_be_visible()
            shot(peer, "devices")
            peer.click("nav [data-tab=send]")
            host.click("#theme")
            shot(host, "dark")
            for width in [320, 375, 430, 768, 1024]:
                peer.set_viewport_size({"width": width, "height": 890})
                shot(peer, "width-" + str(width))
            print("PASS viewport overflow checks, light and dark captures", flush=True)
            # Simulate a drop, including a transient request failure, without a native file picker.
            crashes = []

            def fail_once(route):
                crashes.append(route.request.url)
                route.abort() if len(crashes) == 1 else route.continue_()

            host.route("**/chunk?offset=0", fail_once)
            host.locator("#drop").evaluate("""element => {
                const transfer = new DataTransfer();
                transfer.items.add(new File(['drop test'], 'drag.txt'));
                element.dispatchEvent(new DragEvent('drop',{dataTransfer:transfer,bubbles:true}));
            }""")
            fetch_file(peer, "drag.txt", b"drop test")
            assert len(crashes) == 2 and crashes[0] == crashes[1]
            print("PASS drag and drop with automatic retry", flush=True)
            peer.click('[data-mode="text"]')
            peer.fill("#message", '<img src=x onerror="alert(1)">\n第二行')
            peer.click("#sendText")
            expect(host.locator("#log")).to_contain_text("第二行")
            assert not host.locator("#log img").count()
            host.click("#clear")
            host.click("#confirm")
            expect(peer.locator("#log")).to_contain_text("暂无传输记录")
            assert not list(folder.iterdir())
            host.click("#deviceList button")
            host.click("#revoke")
            host.click("#confirm")
            expect(peer.locator("#login")).to_be_visible()
            assert not errors, errors
            print(
                "PASS escaped text, history + physical cleanup, revocation, no JS exceptions",
                flush=True,
            )
        except Exception:
            print("Page errors", errors)
            for page, name in [(host, "err-host"), (peer, "err-peer")]:
                if args.shots:
                    page.screenshot(path=args.shots / (name + ".png"), full_page=True)
            raise
        finally:
            browser.close()


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    folder = root / "receive"
    folder.mkdir()
    proc = subprocess.Popen(
        [str(args.binary.resolve()), "-no-open", "-port", args.port, "-data", tmp],
        env=dict(os.environ, HOME=tmp),
        stdout=subprocess.PIPE,
        text=True,
    )
    try:
        for line in proc.stdout:
            if line.startswith("LAN:"):
                address = line.split()[-1]
            if line.startswith("Host only"):
                run(line.split()[-1], address, folder)
                break
        else:
            raise RuntimeError("server failed to start")
    finally:
        proc.terminate()
        proc.wait()
