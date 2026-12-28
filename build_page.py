"""Puts the font inside page.html and writes index.html, which the app is built from."""
import base64
def face(weight, name):
    data = base64.b64encode(open(f'font/texgyreheros-{name}-latin.woff2', 'rb').read()).decode()
    return '@font-face{font-family:"TeX Gyre Heros";font-weight:%d;src:url(data:font/woff2;base64,%s) format("woff2")}' % (weight, data)
page = open('page.html', encoding='utf-8').read()
assert '/*FONT*/' in page
open('index.html', 'w', encoding='utf-8', newline='\n').write(page.replace('/*FONT*/', face(400, 'regular') + face(700, 'bold')))
