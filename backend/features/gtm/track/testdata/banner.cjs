// The consent banner in a browser (forge 62f-6), run by TestBannerInBrowser
// with the test server's address. Exits non-zero with what failed.
const { chromium } = require('playwright')
const base = process.argv[2]
const hits = async () => Number(await (await fetch(base + '/hits')).text())
const wait = (ms) => new Promise((r) => setTimeout(r, ms))
async function until(what, ok) {
  for (let i = 0; i < 50; i++) {
    if (await ok()) return
    await wait(100)
  }
  throw new Error('timed out: ' + what)
}
const cookies = async (ctx) => Object.fromEntries((await ctx.cookies()).map((c) => [c.name, c.value]))

;(async () => {
  const browser = await chromium.launch()
  try {
    // Accept
    let ctx = await browser.newContext()
    let page = await ctx.newPage()
    await page.goto(base + '/page')
    const dialog = page.getByRole('dialog', { name: 'Cookie consent' })
    await dialog.waitFor()
    const text = await dialog.innerText()
    if (!text.includes('We keep a cookie <b>only</b> if you say so.') || !text.includes('Privacy policy')) throw new Error('the banner reads: ' + text)
    await wait(300)
    if ((await hits()) !== 0) throw new Error('sent before a choice')
    if ((await cookies(ctx))._axv) throw new Error('a visitor cookie before a choice')
    await dialog.getByRole('button', { name: 'Accept' }).click()
    await until('the view sent', async () => (await hits()) === 1)
    let c = await cookies(ctx)
    if (c._axc !== '1' || !c._axv) throw new Error('after Accept the cookies are ' + JSON.stringify(c))
    if (await dialog.count()) throw new Error('the banner stayed after Accept')
    await page.reload()
    await until('the reload sent', async () => (await hits()) === 2)
    if (await page.getByRole('dialog').count()) throw new Error('the banner came back after Accept')
    await ctx.close()

    // Decline
    ctx = await browser.newContext()
    page = await ctx.newPage()
    await page.goto(base + '/page')
    await page.getByRole('dialog').getByRole('button', { name: 'Decline' }).click()
    await wait(300)
    c = await cookies(ctx)
    if (c._axc !== '0' || c._axv) throw new Error('after Decline the cookies are ' + JSON.stringify(c))
    await page.reload()
    await wait(300)
    if (await page.getByRole('dialog').count()) throw new Error('the banner came back after Decline')
    if ((await hits()) !== 2) throw new Error('sent after Decline')
    await ctx.close()

    // the site's own consent wins
    ctx = await browser.newContext()
    page = await ctx.newPage()
    await page.goto(base + '/page')
    await page.getByRole('dialog').waitFor()
    await page.evaluate(() => window.axiom('consent', true))
    await until('the own consent sent', async () => (await hits()) === 3)
    if (await page.getByRole('dialog').count()) throw new Error('the banner stayed after the site consented')
    await ctx.close()
    console.log('banner walk passed')
  } finally {
    await browser.close()
  }
})().catch((e) => {
  console.error(e.message || e)
  process.exit(1)
})
