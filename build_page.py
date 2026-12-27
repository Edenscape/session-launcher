"""Puts the font inside page.html and writes index.html, which the app is built from."""
import base64
font = base64.b64encode(open('font/space-grotesk-latin-wght-normal.woff2', 'rb').read()).decode()
face = '@font-face{font-family:"Space Grotesk";font-weight:300 700;src:url(data:font/woff2;base64,' + font + ') format("woff2")}'
page = open('page.html', encoding='utf-8').read()
assert '/*FONT*/' in page
open('index.html', 'w', encoding='utf-8', newline='\n').write(page.replace('/*FONT*/', face))
