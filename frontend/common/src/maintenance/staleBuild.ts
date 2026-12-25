// A page left open over a deploy still names the files of the build it was
// opened with, and those are gone: whatever it loads for the first time then
// fails (forge 099-050). Vite says so with vite:preloadError. When the server
// has another build by now, a bar asks the person to reload; nothing reloads
// by itself, since something half-written may be on the page.
//
// Plain DOM on purpose: the failed part may have taken React's tree with it.

// entryOf is the script a build's index.html starts with, whose name changes
// with every build
export function entryOf(html: string): string {
  const tag = /<script\b[^>]*\btype=["']module["'][^>]*>/i.exec(html)?.[0] ?? ''
  return /\bsrc=["']([^"']+)["']/i.exec(tag)?.[1] ?? ''
}

// replaced says whether the served page is another build than the open one
export function replaced(open: string, served: string): boolean {
  const now = entryOf(served)
  return now !== '' && open !== '' && now !== open
}

// notLoaded says whether an error is a file of the page that did not load,
// in the words of Chrome, Firefox and Safari
export function notLoaded(message: string): boolean {
  return /dynamically imported module|importing a module script failed|unable to preload/i.test(message)
}

let asking = false

function showBar() {
  const bar = document.createElement('div')
  bar.setAttribute('role', 'alert')
  bar.style.cssText =
    'position:fixed;top:8px;left:0;right:0;margin:0 auto;width:fit-content;z-index:2000;display:flex;gap:12px;align-items:center;box-sizing:border-box;' +
    'max-width:calc(100vw - 16px);padding:8px 8px 8px 16px;border-radius:4px;background:#0277bd;color:#fff;font:14px/1.4 Roboto,system-ui,sans-serif;box-shadow:0 4px 16px rgba(0,0,0,.4)'
  const text = document.createElement('span')
  text.textContent = 'There is a newer version than the one this page was opened with. Copy anything unsaved, then reload.'
  const button = document.createElement('button')
  button.type = 'button'
  button.textContent = 'Reload'
  button.style.cssText = 'min-height:44px;padding:0 16px;border:1px solid #fff;border-radius:4px;background:transparent;color:inherit;font:inherit;font-weight:500;cursor:pointer'
  button.onclick = () => window.location.reload()
  bar.append(text, button)
  document.body.append(bar)
}

// watchBuild shows the bar once a file is missing because of a new build.
// Called once, by an app's entry.
export function watchBuild() {
  window.addEventListener('vite:preloadError', () => {
    if (asking) return
    asking = true
    const open = document.querySelector<HTMLScriptElement>('script[type="module"][src]')?.getAttribute('src') ?? ''
    // The page itself, past every cache, a service worker's too, which keeps
    // '/' by its whole address; no answer is no news
    fetch(`/?build=${Date.now()}`, { cache: 'no-store', headers: { Accept: 'text/html' } })
      .then((r) => (r.ok ? r.text() : ''))
      .then((html) => {
        if (replaced(open, html)) showBar()
        else asking = false
      })
      .catch(() => {
        asking = false
      })
  })
}
