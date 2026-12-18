// An example renderer: a comic two pages at a time, the first page alone as
// its cover. Right to left when the album's attributes say
// {"direction": "rtl"}, as manga reads.
//
// It shows an album when the album names it (display "spread" in the
// dashboard) or when the album's attributes hold {"layout": "spread"}.

export default function setup(api) {
  const zh = api.lang === 'zh'

  api.registerAlbumRenderer({
    id: 'spread',
    label: zh ? '跨頁閱讀' : 'Two-page spread',
    match: (album) => album.attributes?.layout === 'spread',

    mount(el, ctx) {
      const { album } = ctx
      const rtl = album.attributes?.direction === 'rtl'
      const pages = album.media.filter((m) => m.kind === 'image')

      // The cover alone, then the rest in pairs.
      const spreads = [pages.slice(0, 1)]
      for (let i = 1; i < pages.length; i += 2) spreads.push(pages.slice(i, i + 2))

      el.classList.add('spread')
      for (const pair of spreads) {
        const row = document.createElement('div')
        row.className = 'spread__row'
        row.dir = rtl ? 'rtl' : 'ltr'
        for (const m of pair) {
          const img = document.createElement('img')
          img.src = ctx.mediaUrl(m, 'view')
          img.alt = m.name
          img.loading = 'lazy'
          img.decoding = 'async'
          img.addEventListener('click', () => {
            ctx.progress(m)
            ctx.open(album.media.indexOf(m))
          })
          row.append(img)
        }
        el.append(row)
      }

      // Called when the album goes away: nothing to stop here, but a
      // renderer that listens to the window or runs timers would undo
      // that now.
      return () => el.replaceChildren()
    },
  })
}
