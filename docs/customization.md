# Customising the pages

A stranger who reaches a protected host sees one of these pages, rendered by the server with a strict
Content-Security-Policy:

- the **landing page**: the logo and one line, which is also the button. Enter or a click on the line presses it.
  Space presses it anywhere on the page, even after a click elsewhere took focus from the line. A small inline
  script handles this. The policy admits only that script, by hash, and lets one press through;
- the **refused page**: when the knock is **refused on the phone**, the waiting page (which refreshes every two seconds) is replaced by a quiet page: the same 18 dots in two squares light and fade at random, a few at any time, each on its own slow schedule (CSS only, no code shown, locked to the clock so a reload carries on), with the line `page_line_refused` beneath. It reloads itself every 12 seconds (a `<meta refresh>`, so that a refusal that is **taken back** shows the landing page again), and with reduced motion it shows a static, sparse pattern. It is shown while the browser's ticket lives (15 minutes); after that the landing page is back (the address stays blocked from asking for `deny_block`);
- the **waiting page**: the logo breathing, then the line of text (the lines give way to the next every few seconds), and **beneath it** the code your phone
  shows, drawn as two small squares of dots (for each digit a 3 by 3 square of 6 px circles with 3 px gaps, as many lit as the digit; the squares are 14 px apart). The page reloads itself
  every two seconds; its animations are tied to the clock, so a reload does not restart them.

**Motion on the gate pages.** Where the browser supports cross-document view transitions (`@view-transition`), the logo glides between the landing, waiting and refused pages while the rest crossfades. The press button answers at once (a slight shrink and the accent colour). With `prefers-reduced-motion` only the crossfade is kept. The base style's hash covers these rules. Only the landing page has a script, for the Space key.

Out of the box it is a dark page with a neutral mark in English, set quietly: small (10 px) **upper-case, widely spaced monospace** text (`letter-spacing` .24em) in a
muted grey, with 40 px between the logo and the text. The text is upper-cased by the page's style, so write your lines in ordinary case. The landing line is the page's button and has focus when the page opens; a focused line is
simply lighter (the accent colour), without an underline. The operator can change the logo, the three colours, the font
stack, every line of text, the page title and the language. Nothing on the page names the product; keep it that way if you want
strangers not to learn what is behind the door.

All of it is a **setting** (see [configuration.md](configuration.md#bootstrap-and-settings)): change it in the console's *Appearance* screen
([console.md](console.md)), with `knockknockie settings get` / `settings put`, or through the API (`page` in the settings document, [api.md](api.md#settings)); it
applies to the next page, no restart. The names below are the configuration options (`page_*`), which seed the settings on the first start and **fix** them while they
stay in the configuration file or environment (then the console shows them read-only). In the settings document the same values are `page.title`, `page.lang`,
`page.accent`, `page.background`, `page.text`, `page.font`, `page.landing`, `page.waiting`, `page.refused`, `page.lineSeconds` and `page.logo` (the image itself, base64).

## Logo

```json
{ "page_logo_file": "/etc/knockknockie/logo.svg" }
```

- PNG or SVG, at most 256 KiB. The server recognises the format by its content, not by the file name.
- It is shown 112 CSS pixels wide (at most 112 high), above the text, on the page background. A PNG with a transparent
  background looks best; supply at least 224 pixels of width for sharp rendering on high-density screens.
- The file is embedded into every page as a `data:` URI, so there is no request for it and nothing to host. That is also
  why the size is limited.
- An SVG is shown as an image; scripts inside it do not run, and external references in it are not loaded (the policy
  allows only `data:` images). Make it self-contained.

An SVG that works as a starting point:

```svg
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 112 112" width="112" height="112">
  <circle cx="56" cy="56" r="40" fill="none" stroke="#c8a24a" stroke-width="6"/>
  <circle cx="56" cy="56" r="10" fill="#c8a24a"/>
</svg>
```

In a container, mount the file and point the option at the path inside the container:

```yaml
    volumes:
      - ./logo.svg:/etc/knockknockie/logo.svg:ro
    environment:
      KNOCKKNOCKIE_PAGE_LOGO_FILE: /etc/knockknockie/logo.svg
```

## Colours

| Option | Default | Used for |
|---|---|---|
| `page_color_background` | `#0a0a0b` | the page background |
| `page_color_text` | `#74747a` | the lines of text and the landing line |
| `page_color_accent` | `#e4e4e7` | the lit dots, and the landing line when it has focus (it turns the accent colour, lighter; it is not underlined) |

Values are `#rgb` or `#rrggbb`. The pages declare a dark colour scheme to the browser (`color-scheme: dark`); the colours above
override the look, so a light page is possible (light background, dark text), but the default is built for the dark.

## Fonts

```json
{ "page_font": "\"Iowan Old Style\",Georgia,serif" }
```

`page_font` is a CSS `font-family` list, limited to letters, digits, spaces and `, - _ . ' "` (so nothing can break out of the
style rule). The policy of the pages (`default-src 'none'`) allows no font files and no other requests, so only fonts that are
installed on the visitor's device can be used: name a few and end with a generic family (`sans-serif`, `serif`,
`ui-monospace`). The default is a monospace stack (`ui-monospace`, `SFMono-Regular`, `Menlo`, `Consolas`, `Liberation Mono`, `monospace`): the pages are small, upper-case and widely spaced,
which suits a monospace face. A proportional face (as in the example below) works but is looser at that size; the size, case and spacing are fixed by the page, not by a setting.

## Texts

| Option | Default | Where |
|---|---|---|
| `page_title` | `{host}` | the browser tab title; `{host}` is the requested host, which is what a visitor typed anyway |
| `page_line_landing` | `Press space to wait` | the landing page's button line (1 to 200 characters) |
| `page_lines_waiting` | `Someone has been asked.`, `Waiting for an answer.`, `Still here.`, `This can take a moment.`, `Please keep this page open.` | the waiting page, shown in turn (1 to 12 lines) |
| `page_line_refused` | `Not this time.` | the refused page's line, under the scattering dots (the console shows it as *Refused line*, with a *Refused* preview tab) |
| `page_line_seconds` | `6` | how long each waiting line stays (1 to 3600) |

If there is one waiting line it stays; with several they fade in and out in turn. With reduced-motion set in the visitor's
system, the animations stop and the first line is shown.

Texts are plain text: the server escapes them, so markup in a text is shown literally.

In an environment variable the waiting lines are separated by `|`:

```sh
KNOCKKNOCKIE_PAGE_LINES_WAITING='Someone has been asked.|Waiting for an answer.|Still here.'
```

## Language

`page_lang` sets the `lang` attribute of the pages (a language tag such as `en` or `pl`). It does not translate anything:
the texts are the ones you configure. To run the pages in another language set the lang attribute and the three text options
together, for example Polish:

```json
{
  "page_lang": "pl",
  "page_line_landing": "Naciśnij spację, aby poczekać",
  "page_lines_waiting": ["Ktoś został zapytany.", "Czekamy na odpowiedź.", "Wciąż tu jesteśmy."]
}
```

(`page_title` is language-neutral by default.) The notification texts are configured the same way:

```json
{
  "push_title": "Ktoś puka: {host}",
  "push_body": "Kod {code} · {client} · {where}"
}
```

The apps themselves are in English and Polish and follow the phone's language; the notification text is whatever the
server sends.

## A complete example

```json
{
  "cookie_domain": "example.com",
  "public_url": "https://knock.example.com",
  "page_title": "Private",
  "page_logo_file": "/etc/knockknockie/logo.svg",
  "page_color_background": "#101418",
  "page_color_text": "#8a94a0",
  "page_color_accent": "#c8a24a",
  "page_font": "\"Iowan Old Style\",Georgia,serif",
  "page_line_landing": "Knock",
  "page_lines_waiting": ["Someone has been told.", "Waiting."],
  "page_line_seconds": 5
}
```

This was loaded by `knockknockie config check` and rendered by the server (the logo, colours, font and lines appear in the
page).

## Trying a change

The console's *Appearance* screen shows two **live previews**, the landing page and the waiting page, rendered by the gate's own code with the values you have typed;
nothing applies until you save. Without the console, run the server with the new settings and ask the gate for the page the way a proxy would (no proxy needed; use the secret
if you have set one):

```sh
curl -s -H 'Accept: text/html' -H 'X-KK-Host: app.example.com' \
  -H "X-KK-Proxy-Secret: $KK_PROXY_SECRET" http://127.0.0.1:8080/verify > landing.html
open landing.html            # or xdg-open on Linux; the request returned a 403 with this body
```

The waiting page appears after a press, in the browser. The default mark that ships with the server is a neutral one; replace it with your own as above. The Knockie apps have their own look and are not affected by these options.
