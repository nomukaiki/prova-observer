/** What differs between two screenshots of the same screen (ADR 0058). It runs in the browser.
 *  Rows that match are lined up first, so something added at the top of a page does not mark
 *  everything it pushed down. */

export type Pixels = { data: Uint8ClampedArray; width: number; height: number };

/** Differences on one screenshot: an SVG path around them, in the screenshot's own pixels. */
export type Marks = { width: number; height: number; path: string; count: number };

export type Diff = { approved: Marks; now: Marks };

const DELTA = 24; // a pixel differs when a colour channel moves by more than this (0..255)
const CELLS = 160; // differences are marked on a grid about this many cells wide

/** A fingerprint of each row, blind to colour changes too small to see. */
function rowHashes({ data, width, height }: Pixels): Int32Array {
  const px = new Uint32Array(data.buffer, data.byteOffset, width * height);
  const out = new Int32Array(height);
  for (let y = 0, i = 0; y < height; y++) {
    let h = 0x811c9dc5;
    for (const end = i + width; i < end; i++) h = Math.imul(h ^ (px[i] & 0x00f8f8f8), 0x01000193) ^ (h >>> 15);
    out[y] = h;
  }
  return out;
}

/** Rows found exactly once in each screenshot, in an order both share (a patience diff). */
function anchors(a: Int32Array, b: Int32Array): [number, number][] {
  const once = (rows: Int32Array) => {
    const at = new Map<number, number>();
    rows.forEach((h, y) => at.set(h, at.has(h) ? -1 : y));
    return at;
  };
  const inB = once(b);
  const pairs: [number, number][] = [];
  for (const [h, y] of once(a)) {
    const other = inB.get(h) ?? -1;
    if (y >= 0 && other >= 0) pairs.push([y, other]);
  }
  pairs.sort((p, q) => p[0] - q[0]);
  // The longest run of pairs that also goes down in b.
  const tails: number[] = [];
  const before = new Int32Array(pairs.length);
  pairs.forEach(([, y], i) => {
    let lo = 0;
    let hi = tails.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (pairs[tails[mid]][1] < y) lo = mid + 1;
      else hi = mid;
    }
    before[i] = lo > 0 ? tails[lo - 1] : -1;
    tails[lo] = i;
  });
  const out: [number, number][] = [];
  for (let i = tails.length ? tails[tails.length - 1] : -1; i >= 0; i = before[i]) out.push(pairs[i]);
  return out.reverse();
}

const BUCKETS = 64;

/** The brightness of a row in broad strokes, to line up rows that are alike but not the same. */
function strokes({ data, width }: Pixels, from: number, to: number): Uint8Array[] {
  const out: Uint8Array[] = [];
  for (let y = from; y < to; y++) {
    const row = new Uint8Array(BUCKETS);
    for (let k = 0; k < BUCKETS; k++) {
      const x0 = Math.floor((k * width) / BUCKETS);
      const x1 = Math.max(x0 + 1, Math.floor(((k + 1) * width) / BUCKETS));
      let sum = 0;
      for (let i = (y * width + x0) * 4, end = (y * width + x1) * 4; i < end; i += 4) sum += (data[i] * 77 + data[i + 1] * 150 + data[i + 2] * 29) >> 8;
      row[k] = sum / (x1 - x0);
    }
    out.push(row);
  }
  return out;
}

const alike = (a: Uint8Array, b: Uint8Array) => {
  for (let k = 0; k < BUCKETS; k++) if (Math.abs(a[k] - b[k]) > 5) return false;
  return true;
};

const MAX_TABLE = 1_500_000; // longer stretches are compared row by row instead

/** Lines up two stretches: the most rows that are alike, in order, preferring the same ones. */
function align(a: Uint8Array[], b: Uint8Array[], equal: (i: number, j: number) => boolean): [number, number][] {
  const W = b.length + 1;
  if (!a.length || !b.length || (a.length + 1) * W > MAX_TABLE) return [];
  const best = new Uint16Array((a.length + 1) * W);
  const same = new Uint8Array(a.length * W);
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--) {
      const s = equal(i, j) ? 3 : alike(a[i], b[j]) ? 2 : 0;
      same[i * W + j] = s;
      best[i * W + j] = Math.max(best[(i + 1) * W + j], best[i * W + j + 1], s ? best[(i + 1) * W + j + 1] + s : 0);
    }
  const out: [number, number][] = [];
  for (let i = 0, j = 0; i < a.length && j < b.length; ) {
    if (same[i * W + j] && best[i * W + j] === best[(i + 1) * W + j + 1] + same[i * W + j]) out.push([i++, j++]);
    else if (best[(i + 1) * W + j] >= best[i * W + j + 1]) i++;
    else j++;
  }
  return out;
}

class Grid {
  readonly size: number;
  readonly cols: number;
  readonly rows: number;
  private on: Uint8Array;
  readonly img: Pixels;
  constructor(img: Pixels) {
    this.img = img;
    this.size = Math.max(4, Math.round(img.width / CELLS));
    this.cols = Math.ceil(img.width / this.size);
    this.rows = Math.ceil(img.height / this.size);
    this.on = new Uint8Array(this.cols * this.rows);
  }
  mark(x: number, y: number) {
    this.on[Math.floor(y / this.size) * this.cols + Math.floor(x / this.size)] = 1;
  }
  /** Leaves a margin around each difference, which also joins the letters of a word. */
  private grow() {
    const out = new Uint8Array(this.on.length);
    for (let y = 0; y < this.rows; y++)
      for (let x = 0; x < this.cols; x++) {
        if (!this.on[y * this.cols + x]) continue;
        for (let v = Math.max(0, y - 1); v <= Math.min(this.rows - 1, y + 1); v++)
          for (let u = Math.max(0, x - 1); u <= Math.min(this.cols - 1, x + 1); u++) out[v * this.cols + u] = 1;
      }
    this.on = out;
  }
  /** Squares off each difference that nearly fills its box. A ragged edge says nothing. */
  private square() {
    const { cols, rows, on } = this;
    const seen = new Uint8Array(on.length);
    for (let s = 0; s < on.length; s++) {
      if (!on[s] || seen[s]) continue;
      const cells = [s];
      seen[s] = 1;
      let [x0, y0, x1, y1] = [cols, rows, 0, 0];
      for (let n = 0; n < cells.length; n++) {
        const c = cells[n];
        const x = c % cols;
        const y = (c - x) / cols;
        x0 = Math.min(x0, x), x1 = Math.max(x1, x), y0 = Math.min(y0, y), y1 = Math.max(y1, y);
        for (const next of [x > 0 ? c - 1 : -1, x < cols - 1 ? c + 1 : -1, c - cols, c + cols])
          if (next >= 0 && next < on.length && on[next] && !seen[next]) seen[next] = 1, cells.push(next);
      }
      if (cells.length * 2 < (x1 - x0 + 1) * (y1 - y0 + 1)) continue;
      for (let y = y0; y <= y1; y++) for (let x = x0; x <= x1; x++) on[y * cols + x] = seen[y * cols + x] = 1;
    }
  }
  marks(): Marks {
    this.grow();
    this.square();
    const { cols, rows, size, img } = this;
    const at = (x: number, y: number) => x >= 0 && y >= 0 && x < cols && y < rows && this.on[y * cols + x] === 1;
    // The sides of marked cells that face unmarked ones, clockwise, by the corner they leave from.
    const W = cols + 1;
    const edges = new Map<number, number[]>();
    const add = (x0: number, y0: number, x1: number, y1: number) => {
      const from = y0 * W + x0;
      const list = edges.get(from);
      if (list) list.push(y1 * W + x1);
      else edges.set(from, [y1 * W + x1]);
    };
    for (let y = 0; y < rows; y++)
      for (let x = 0; x < cols; x++) {
        if (!at(x, y)) continue;
        if (!at(x, y - 1)) add(x, y, x + 1, y);
        if (!at(x + 1, y)) add(x + 1, y, x + 1, y + 1);
        if (!at(x, y + 1)) add(x + 1, y + 1, x, y + 1);
        if (!at(x - 1, y)) add(x, y + 1, x, y);
      }
    let path = "";
    let count = 0;
    for (const start of edges.keys()) {
      while (edges.get(start)!.length) {
        const loop: [number, number][] = [];
        let area = 0;
        let p = start;
        do {
          const q = edges.get(p)!.pop()!;
          const [x0, y0, x1, y1] = [p % W, Math.floor(p / W), q % W, Math.floor(q / W)];
          area += x0 * y1 - x1 * y0;
          loop.push([Math.min(x0 * size, img.width), Math.min(y0 * size, img.height)]);
          p = q;
        } while (p !== start);
        if (area > 0) count++; // holes run the other way
        const n = loop.length;
        const corners = loop.filter(([x, y], i) => {
          const [px, py] = loop[(i + n - 1) % n];
          const [nx, ny] = loop[(i + 1) % n];
          return !((px === x && x === nx) || (py === y && y === ny));
        });
        path += `M${corners.map((c) => c.join(" ")).join("L")}Z`;
      }
    }
    return { width: img.width, height: img.height, path, count };
  }
}

/** Compares two screenshots, or returns null when their widths differ: text then wraps and
 *  renders differently, and nearly everything would be marked. */
export function diffPixels(a: Pixels, b: Pixels): Diff | null {
  if (a.width !== b.width) return null;
  const w = a.width;
  const ha = rowHashes(a);
  const hb = rowHashes(b);
  const ga = new Grid(a);
  const gb = new Grid(b);

  const differs = (p: Pixels, i: number, q: Pixels, j: number) =>
    Math.abs(p.data[i] - q.data[j]) > DELTA || Math.abs(p.data[i + 1] - q.data[j + 1]) > DELTA || Math.abs(p.data[i + 2] - q.data[j + 2]) > DELTA;

  // Rows only one screenshot has: what stands out from the rows around them, so the page's
  // background and the sides of a box are left alone.
  const extra = (img: Pixels, g: Grid, from: number, to: number) => {
    const above = from > 0 ? from - 1 : from;
    const below = to < img.height ? to : above;
    for (let y = from; y < to; y++)
      for (let x = 0; x < w; x++) {
        const i = (y * w + x) * 4;
        if (differs(img, i, img, (above * w + x) * 4) && differs(img, i, img, (below * w + x) * 4)) g.mark(x, y);
      }
  };

  // Rows [ya, ea) against rows [yb, eb), from the top down.
  const compare = (ya: number, ea: number, yb: number, eb: number) => {
    const both = Math.min(ea - ya, eb - yb);
    for (let r = 0; r < both; r++)
      for (let x = 0; x < w; x++)
        if (differs(a, ((ya + r) * w + x) * 4, b, ((yb + r) * w + x) * 4)) ga.mark(x, ya + r), gb.mark(x, yb + r);
    extra(a, ga, ya + both, ea);
    extra(b, gb, yb + both, eb);
  };

  let ya = 0;
  let yb = 0;
  for (const [na, nb] of [...anchors(ha, hb), [a.height, b.height]]) {
    let ea = na;
    let eb = nb;
    while (ya < ea && yb < eb && ha[ya] === hb[yb]) ya++, yb++;
    while (ea > ya && eb > yb && ha[ea - 1] === hb[eb - 1]) ea--, eb--;
    if (ya < ea || yb < eb) {
      const [sa, sb] = [ya, yb];
      for (const [i, j] of align(strokes(a, sa, ea), strokes(b, sb, eb), (i, j) => ha[sa + i] === hb[sb + j])) {
        compare(ya, sa + i, yb, sb + j);
        compare(sa + i, sa + i + 1, sb + j, sb + j + 1);
        ya = sa + i + 1;
        yb = sb + j + 1;
      }
      compare(ya, ea, yb, eb);
    }
    ya = na;
    yb = nb;
  }
  return { approved: ga.marks(), now: gb.marks() };
}

const MAX_PIXELS = 16_000_000; // Safari on phones refuses larger canvases

async function load(url: string): Promise<HTMLImageElement> {
  const img = new Image();
  img.src = url;
  await img.decode();
  return img;
}

function read(img: HTMLImageElement, scale: number): Pixels {
  const c = document.createElement("canvas");
  c.width = Math.max(1, Math.round(img.naturalWidth * scale));
  c.height = Math.max(1, Math.round(img.naturalHeight * scale));
  const ctx = c.getContext("2d", { willReadFrequently: true });
  if (!ctx) throw new Error("no canvas");
  ctx.drawImage(img, 0, 0, c.width, c.height);
  const px = ctx.getImageData(0, 0, c.width, c.height);
  c.width = c.height = 0; // Safari keeps a canvas's memory until it is emptied
  return px;
}

let queue: Promise<unknown> = Promise.resolve();

/** Compares two screenshots by address, one pair at a time: a full-page one takes many megabytes. */
export function diffImages(approved: string, now: string): Promise<Diff | null> {
  const run = async () => {
    const [a, b] = await Promise.all([load(approved), load(now)]);
    if (a.naturalWidth !== b.naturalWidth) return null;
    const scale = Math.min(1, Math.sqrt(MAX_PIXELS / (a.naturalWidth * Math.max(a.naturalHeight, b.naturalHeight))));
    return diffPixels(read(a, scale), read(b, scale));
  };
  const out = queue.then(run, run);
  queue = out.catch(() => undefined);
  return out;
}
