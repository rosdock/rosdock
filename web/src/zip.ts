// Files of the export (D-140) made in the browser without a library: a ZIP file that stores
// its files as they are (pictures compress badly anyway), and a PNG without its metadata.

const crcTable = (() => {
  const t = new Uint32Array(256)
  for (let n = 0; n < 256; n++) {
    let c = n
    for (let k = 0; k < 8; k++) {
      c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    }
    t[n] = c >>> 0
  }
  return t
})()

/** crc32 is the checksum of ZIP and PNG. */
export function crc32(data: Uint8Array, start = 0, end = data.length): number {
  let c = 0xffffffff
  for (let i = start; i < end; i++) {
    c = (crcTable[(c ^ (data[i] ?? 0)) & 0xff] ?? 0) ^ (c >>> 8)
  }
  return (c ^ 0xffffffff) >>> 0
}

export interface ZipFile {
  name: string
  data: Uint8Array
}

/**
 * zip packs files into a ZIP file with the method "stored". Names are UTF-8 (flag bit 11);
 * time is the given UTC time. The format allows 65 535 files of up to 4 GiB; an export is far
 * smaller.
 */
export function zip(files: ZipFile[], time: Date): Uint8Array<ArrayBuffer> {
  const enc = new TextEncoder()
  const dosTime = (time.getUTCHours() << 11) | (time.getUTCMinutes() << 5) | Math.floor(time.getUTCSeconds() / 2)
  const dosDate = ((Math.max(1980, time.getUTCFullYear()) - 1980) << 9) | ((time.getUTCMonth() + 1) << 5) | time.getUTCDate()
  const parts: Uint8Array[] = []
  const central: Uint8Array[] = []
  let offset = 0
  for (const f of files) {
    const name = enc.encode(f.name)
    const crc = crc32(f.data)
    const local = new Uint8Array(30 + name.length)
    const lv = new DataView(local.buffer)
    lv.setUint32(0, 0x04034b50, true)
    lv.setUint16(4, 20, true) // version needed
    lv.setUint16(6, 0x0800, true) // UTF-8 names
    lv.setUint16(8, 0, true) // stored
    lv.setUint16(10, dosTime, true)
    lv.setUint16(12, dosDate, true)
    lv.setUint32(14, crc, true)
    lv.setUint32(18, f.data.length, true)
    lv.setUint32(22, f.data.length, true)
    lv.setUint16(26, name.length, true)
    local.set(name, 30)
    parts.push(local, f.data)

    const c = new Uint8Array(46 + name.length)
    const cv = new DataView(c.buffer)
    cv.setUint32(0, 0x02014b50, true)
    cv.setUint16(4, 20, true) // made by
    cv.setUint16(6, 20, true)
    cv.setUint16(8, 0x0800, true)
    cv.setUint16(10, 0, true)
    cv.setUint16(12, dosTime, true)
    cv.setUint16(14, dosDate, true)
    cv.setUint32(16, crc, true)
    cv.setUint32(20, f.data.length, true)
    cv.setUint32(24, f.data.length, true)
    cv.setUint16(28, name.length, true)
    cv.setUint32(42, offset, true)
    c.set(name, 46)
    central.push(c)
    offset += local.length + f.data.length
  }
  const size = central.reduce((n, c) => n + c.length, 0)
  const end = new Uint8Array(22)
  const ev = new DataView(end.buffer)
  ev.setUint32(0, 0x06054b50, true)
  ev.setUint16(8, files.length, true)
  ev.setUint16(10, files.length, true)
  ev.setUint32(12, size, true)
  ev.setUint32(16, offset, true)
  return concat([...parts, ...central, end])
}

export function concat(parts: Uint8Array[]): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const p of parts) {
    out.set(p, at)
    at += p.length
  }
  return out
}

const PNG_SIGNATURE = [137, 80, 78, 71, 13, 10, 26, 10]
/** The chunks a picture needs; text, time, EXIF and every other one are left out. */
const KEEP = new Set(['IHDR', 'PLTE', 'tRNS', 'IDAT', 'IEND'])

/**
 * stripPNG returns the PNG without metadata (6.17: no real value in the metadata of a PNG):
 * only the chunks that make the picture. Anything that is not a PNG gives an error.
 */
export function stripPNG(png: Uint8Array): Uint8Array<ArrayBuffer> {
  if (png.length < 8 || PNG_SIGNATURE.some((b, i) => png[i] !== b)) {
    throw new Error('not a PNG')
  }
  const view = new DataView(png.buffer, png.byteOffset, png.byteLength)
  const out: Uint8Array[] = [png.subarray(0, 8)]
  let at = 8
  let ended = false
  while (at + 12 <= png.length) {
    const len = view.getUint32(at)
    const type = String.fromCharCode(...png.subarray(at + 4, at + 8))
    const end = at + 12 + len
    if (end > png.length) {
      throw new Error('PNG cut off')
    }
    if (KEEP.has(type)) {
      out.push(png.subarray(at, end))
    }
    at = end
    if (type === 'IEND') {
      ended = true
      break
    }
  }
  if (!ended) {
    throw new Error('PNG cut off')
  }
  return concat(out)
}

/** pngChunks lists the chunk types of a PNG, for the tests. */
export function pngChunks(png: Uint8Array): string[] {
  const view = new DataView(png.buffer, png.byteOffset, png.byteLength)
  const out: string[] = []
  for (let at = 8; at + 12 <= png.length; at += 12 + view.getUint32(at)) {
    out.push(String.fromCharCode(...png.subarray(at + 4, at + 8)))
  }
  return out
}
