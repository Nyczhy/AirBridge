"""Inspect the actual app, including native-size, zoomed and reduced-motion layouts."""

import argparse
import io
import os
import shutil
import subprocess
import tempfile
from pathlib import Path

from PIL import Image, ImageChops
from playwright.sync_api import expect, sync_playwright

parser = argparse.ArgumentParser()
parser.add_argument("binary", type=Path)
parser.add_argument("--port", default="18767")
parser.add_argument("--shots", type=Path)
args = parser.parse_args()
if args.shots:
    args.shots.mkdir(exist_ok=True, parents=True)

# An action may be scrolled outside the viewport, but must still have a large
# enough hit box when it is reached. No value is taken from a mocked UI.
CHECK = """() => {
 const errors=[];
 const visible=e=>e.getClientRects().length>0;
 const sel=e=>e.id || (e.tagName+'.'+e.className+' '+e.textContent.slice(0,10));
 const size=parseFloat(getComputedStyle(document.documentElement).fontSize)/16;
 if(document.documentElement.scrollWidth>innerWidth) errors.push('overflow '+document.documentElement.scrollWidth+'/'+innerWidth);
 for(const e of document.querySelectorAll('button,a,input,textarea')){
   if(!visible(e))continue;
   const r=e.getBoundingClientRect();
   if(r.width<43.95 || r.height<43.95)errors.push('small '+sel(e)+' '+r.width+'×'+r.height);
   if(r.x<-.5||r.right>innerWidth+.5)errors.push('outside '+sel(e));
 }
 for(const e of document.querySelectorAll('.card,.glass')){
   if(!visible(e))continue;
   const style=getComputedStyle(e);
   const glass=e.classList.contains('glass');
   if(glass!==style.backdropFilter.includes('blur(26px)'))errors.push('material '+sel(e));
   if(!glass && !['rgb(255, 255, 255)','rgb(28, 28, 30)'].includes(style.backgroundColor))errors.push('card '+sel(e));
 }
 for(const e of document.querySelectorAll('body *:not(svg):not(svg *)')){
   if(!visible(e))continue;
   const style=getComputedStyle(e);
   if(style.backgroundImage.includes('gradient'))errors.push('gradient '+sel(e));
   const font=parseFloat(style.fontSize)/size;
   const line=parseFloat(style.lineHeight)/size;
   const tier={12:16,13:18,15:22,17:24,20:28,28:34}[font];
   if(!tier||Math.abs(tier-line)>.05 || !['400','500','600','700'].includes(style.fontWeight))
       errors.push('type '+sel(e)+' '+font+'/'+line+' '+style.fontWeight);
 }
 for(const e of document.querySelectorAll('.head,header,nav,.actions')){
   if(!visible(e))continue;
   const rects=Array.from(e.children).filter(visible).map(b=>b.getBoundingClientRect());
   rects.forEach((a,i)=>rects.slice(i+1).forEach(b=>{
     if(Math.min(a.right,b.right)-Math.max(a.left,b.left)>1 && Math.min(a.bottom,b.bottom)-Math.max(a.top,b.top)>1)
       errors.push('overlap '+sel(e));
   }));
 }
 return [...new Set(errors)];
}"""
failures = []


def check(page, name, shot=False):
    page.wait_for_timeout(100)
    problems = page.evaluate(CHECK)
    if problems:
        print(name, problems[:8], flush=True)
        failures.append(name)
    if shot or problems:
        raw = page.screenshot()
        # Named system greys in the specification differ by up to 7 RGB levels.
        r, g, b = Image.open(io.BytesIO(raw)).convert("RGB").split()
        distance = max(
            ImageChops.difference(a, b).getextrema()[1]
            for a, b in ((r, g), (r, b), (g, b))
        )
        if distance > 8:
            failures.append(f"{name} chroma {distance}")
        if args.shots:
            (args.shots / (name + ".png")).write_bytes(raw)


def run(host_url, address):
    with sync_playwright() as pw:
        browser = pw.chromium.launch(
            executable_path=shutil.which("chromium"), args=["--no-proxy-server"]
        )
        page = browser.new_page(
            viewport={"width": 1280, "height": 880},
            reduced_motion="reduce",
            color_scheme="light",
        )
        page.on("pageerror", lambda err: failures.append(str(err)))
        page.set_default_timeout(15000)
        page.goto(host_url)
        expect(page.locator("main")).to_be_visible()
        check(page, "host-start", True)
        before = page.locator("header").bounding_box()
        page.click("#add")
        code = page.locator("#pairCode").inner_text()
        check(page, "dialog", True)
        assert page.locator("header").bounding_box()["x"] == before["x"]
        peer = browser.new_page(
            viewport={"width": 390, "height": 844},
            has_touch=True,
            is_mobile=True,
            reduced_motion="reduce",
        )
        peer.goto(address)
        expect(peer.locator("#loginForm")).to_be_visible()
        check(peer, "login", True)
        peer.fill("#nickname", "传输测试用长名称的移动设备")
        peer.fill("#pin", code)
        peer.click("#loginForm button")
        expect(peer.locator("main")).to_be_visible()
        expect(page.locator("dialog")).not_to_be_visible()
        # Submit real messages and an empty file into the temporary database.
        filename = "周末旅行的照片与原始文件" + ("ABCD-" * 20) + ".zip"
        peer.evaluate(
            """async name=>{
         for(const body of [{kind:'text',text:'测试消息'}, {kind:'text',text:'长文本'.repeat(60)}, {kind:'file',size:0,name}]){
           const res=await fetch('/api/items',{method:'POST',headers:{'X-AirBridge':'1','Content-Type':'application/json'},body:JSON.stringify({...body,to:'host'})});
           if(!res.ok)throw Error(await res.text());
         }
         await sync();
        }""",
            filename,
        )
        expect(page.locator("#log .row")).to_have_count(3)
        page.click('[data-mode="text"]')
        page.fill("#message", "https://example.org/")
        check(page, "compose", True)
        page.click('[data-mode="file"]')
        page.click("[data-filter=out]")
        expect(page.locator("#log .row")).to_have_count(0)
        page.click("[data-filter=in]")
        expect(page.locator("#log .row")).to_have_count(3)
        page.click("[data-filter=all]")
        assert page.locator("header").bounding_box()["x"] == before["x"]
        page.evaluate("window.scrollTo(0,2000)")
        assert abs(page.locator("header").bounding_box()["y"] - before["y"]) < 1
        page.evaluate("window.scrollTo(0,0)")
        page.click("#settings")
        check(page, "settings", True)
        page.click("#close")
        print(
            "Checked real pairing, settings, filter changes and sticky position",
            flush=True,
        )
        for width in [320, 390, 768, 801, 1024, 1440]:
            page.set_viewport_size({"width": width, "height": 840})
            for factor in [1, 2]:
                page.evaluate(
                    'factor=>document.documentElement.style.fontSize=16*factor+"px"',
                    factor,
                )
                name = f"w{width}-x{factor}"
                check(page, name, False)
                if width <= 800:
                    page.click("nav [data-tab=devices]")
                    check(page, name + "-devices", width == 390)
                    page.click("nav [data-tab=records]")
                    check(page, name + "-records", width == 390)
                    page.locator(".expand").first.click()
                    expect(page.locator(".expanded strong")).to_have_text(filename)
                    assert page.locator(".expanded strong").evaluate(
                        "el=>el.scrollWidth<=el.clientWidth+1"
                    )
                    check(page, name + "-expanded")
                    page.locator(".expand").first.click()
                    page.click("nav [data-tab=send]")
            page.evaluate('document.documentElement.style.fontSize=""')
        page.set_viewport_size({"width": 780, "height": 360})
        check(page, "landscape", True)
        button = page.locator("#choose").bounding_box()
        assert button["y"] + button["height"] < page.locator("nav").bounding_box()["y"]
        page.click("nav [data-tab=records]")
        check(page, "landscape-history")
        page.click("nav [data-tab=devices]")
        check(page, "landscape-devices")
        peer.click("#theme")
        peer.mouse.move(0, 0)
        check(peer, "phone-night", True)
        peer.click("#allRecords")
        check(peer, "phone-history-night", True)
        peer.click("nav [data-tab=devices]")
        check(peer, "phone-devices-night", True)
        assert peer.evaluate("document.getAnimations().length") == 0
        browser.close()
    assert not failures, failures
    print(
        "PASS UI audit at 6 widths, 100% and 200% root text, controls, typography, neutral palette, long names and reduced motion."
    )


with tempfile.TemporaryDirectory() as tmp:
    proc = subprocess.Popen(
        [str(args.binary.resolve()), "-no-open", "-port", args.port, "-data", tmp],
        stdout=subprocess.PIPE,
        text=True,
        env=dict(os.environ, HOME=tmp),
    )
    try:
        for line in proc.stdout:
            if line.startswith("LAN:"):
                address = line.split()[-1]
            if line.startswith("Host only"):
                run(line.split()[-1], address)
                break
        else:
            raise RuntimeError("could not start test server")
    finally:
        proc.terminate()
        proc.wait()
