import { computed, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { mediaUrl, type Media } from './api'

// --- toast --------------------------------------------------------------------

export const toastText = ref('')
let toastTimer = 0

export function toast(text: string) {
  toastText.value = text
  window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => (toastText.value = ''), 2400)
}

// --- formatting -----------------------------------------------------------------

export function bytes(n: number): string {
  if (n < 1024 * 1024) return `${Math.max(n ? 1 : 0, Math.round(n / 1024))} KB`
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(n < 10 * 1024 ** 2 ? 1 : 0)} MB`
  return `${(n / 1024 ** 3).toFixed(1)} GB`
}

export function ago(iso: string): string {
  const s = (Date.now() - new Date(iso).getTime()) / 1000
  if (s < 60) return '剛剛'
  if (s < 3600) return `${Math.floor(s / 60)} 分鐘前`
  if (s < 86400) return `${Math.floor(s / 3600)} 小時前`
  if (s < 86400 * 30) return `${Math.floor(s / 86400)} 天前`
  return new Date(iso).toLocaleDateString('zh-TW')
}

export const isGif = (m: Media) => /\.gif$/i.test(m.name)

/** A strip so tall that fitting it on screen makes it unreadable. */
export const isLong = (img: HTMLImageElement) => img.naturalHeight > 2.2 * img.naturalWidth

// --- endless lists -------------------------------------------------------------

/** Calls load whenever the element with this template ref nears the viewport. */
export function useSentinel(refName: string, load: () => void) {
  const el = useTemplateRef<HTMLElement>(refName)
  let observer: IntersectionObserver | undefined
  watch(
    el,
    (node) => {
      observer?.disconnect()
      if (!node) return
      observer = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && load(), { rootMargin: '800px' })
      observer.observe(node)
    },
    { flush: 'post' },
  )
  onBeforeUnmount(() => observer?.disconnect())
  // An observer reports changes only, so a sentinel still in view after a
  // short page has to be looked at again.
  return () => {
    if (!el.value || !observer) return
    observer.unobserve(el.value)
    observer.observe(el.value)
  }
}

// --- full-screen viewer -------------------------------------------------------

/**
 * Which picture the full-screen viewer shows, kept in the URL (?i=3) so the
 * back gesture closes the viewer instead of leaving the page. -1 is closed.
 */
export function useViewer() {
  const route = useRoute()
  const router = useRouter()
  const page = route.name // a kept-alive page must ignore another page's ?i=
  const index = computed(() => {
    const n = typeof route.query.i === 'string' ? Number(route.query.i) : -1
    return route.name === page && Number.isInteger(n) ? n : -1
  })
  const at = (i: number) => ({ query: { ...route.query, i: String(i) } })
  return {
    index,
    open: (i: number) => void router.push(at(i)),
    move: (i: number) => void router.replace(at(i)),
    close() {
      if (window.history.state?.back) return router.back()
      const { i: _, ...query } = route.query
      void router.replace({ query })
    },
  }
}

// --- sharing --------------------------------------------------------------------

export function download(m: Media) {
  const a = document.createElement('a')
  a.href = mediaUrl(m, 'orig')
  a.download = m.name
  a.click()
}

/**
 * Hands the picture itself to another app: the share sheet on phones, the
 * clipboard on computers (ready to paste into Discord), else a download.
 */
export async function share(m: Media) {
  try {
    const blob = await (await fetch(mediaUrl(m, 'orig'))).blob()
    const file = new File([blob], m.name, { type: blob.type })
    if (navigator.canShare?.({ files: [file] }) && matchMedia('(pointer: coarse)').matches) {
      await navigator.share({ files: [file] })
      return
    }
    if (m.kind === 'image' && !isGif(m) && navigator.clipboard?.write) {
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': toPng(blob) })])
      toast('已複製圖片，可以直接貼上')
      return
    }
    download(m)
  } catch (err) {
    const name = (err as Error).name
    if (name === 'AbortError') return
    // Phones only allow sharing right after a tap, and the download may have
    // outlasted that. The file is cached now, so a second tap is quick enough.
    toast(name === 'NotAllowedError' ? '準備好了，再按一次分享' : '分享失敗')
  }
}

/** The clipboard accepts PNG only. */
async function toPng(blob: Blob): Promise<Blob> {
  if (blob.type === 'image/png') return blob
  const bmp = await createImageBitmap(blob)
  const canvas = document.createElement('canvas')
  canvas.width = bmp.width
  canvas.height = bmp.height
  canvas.getContext('2d')!.drawImage(bmp, 0, 0)
  return new Promise((ok, no) => canvas.toBlob((b) => (b ? ok(b) : no(new Error('encode'))), 'image/png'))
}
