/** Finding how long part of a video stays the same, so a comment pinned to a frame stays on
 *  screen while what it points at is visible (ADR 0041). It runs in the browser on a hidden
 *  copy of the video: frames are drawn small onto a canvas and compared with the first. */

const WIDTH = 160; // frames are compared at this width: enough to see a screen change
const MAX_SAMPLES = 150; // seeks per search; each is a few milliseconds on a local video
const MIN_STEP = 0.2; // seconds between samples on short stretches
const REGION = 0.24; // around a pin, this share of the frame's width and height is watched
const PIXEL_DELTA = 12; // a pixel changed when its brightness or colour moves by more than this (0..255): above compression noise, below pale UI colours on white
const CHANGED_SHARE = 0.03; // the region changed when this share of its pixels did

type Pin = { x: number; y: number };

function seek(v: HTMLVideoElement, t: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(new DOMException("aborted", "AbortError"));
    // Already there: browsers may not seek (nor say so) to the time a video is at.
    if (!v.seeking && Math.abs(v.currentTime - t) < 1e-6) return resolve();
    const done = () => (v.removeEventListener("seeked", done), v.removeEventListener("error", fail), resolve());
    const fail = () => (v.removeEventListener("seeked", done), v.removeEventListener("error", fail), reject(new Error("video error")));
    v.addEventListener("seeked", done);
    v.addEventListener("error", fail);
    v.currentTime = t;
  });
}

function loaded(v: HTMLVideoElement): Promise<void> {
  return new Promise((resolve, reject) => {
    if (v.readyState >= 2) return resolve();
    v.addEventListener("loadeddata", () => resolve(), { once: true });
    v.addEventListener("error", () => reject(new Error("video error")), { once: true });
  });
}

/** Brightness and colour (Y, Cb, Cr) of each pixel of the watched region of the current
 *  frame. Brightness alone misses a blue box turning green. */
function sample(v: HTMLVideoElement, ctx: CanvasRenderingContext2D, w: number, h: number, pin: Pin | null): Uint8ClampedArray {
  ctx.drawImage(v, 0, 0, w, h);
  let x0 = 0;
  let y0 = 0;
  let rw = w;
  let rh = h;
  if (pin) {
    rw = Math.max(8, Math.round(w * REGION));
    rh = Math.max(8, Math.round(h * REGION));
    x0 = Math.min(w - rw, Math.max(0, Math.round(pin.x * w - rw / 2)));
    y0 = Math.min(h - rh, Math.max(0, Math.round(pin.y * h - rh / 2)));
  }
  const px = ctx.getImageData(x0, y0, rw, rh).data; // throws if the video is from another origin
  const out = new Uint8ClampedArray(rw * rh * 3);
  for (let i = 0, j = 0; i < px.length; i += 4, j += 3) {
    const y = (px[i] * 77 + px[i + 1] * 150 + px[i + 2] * 29) >> 8;
    out[j] = y;
    out[j + 1] = 128 + (px[i + 2] - y) * 0.564;
    out[j + 2] = 128 + (px[i] - y) * 0.713;
  }
  return out;
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** "seeked" can fire before the new frame is ready to draw (Chrome then draws the frame shown
 *  before, such as the last one after the duration probe), so a frame counts only once two
 *  draws a moment apart agree. */
async function settled(v: HTMLVideoElement, ctx: CanvasRenderingContext2D, w: number, h: number, pin: Pin | null): Promise<Uint8ClampedArray> {
  let a = sample(v, ctx, w, h, pin);
  for (let i = 0; i < 5; i++) {
    await wait(40);
    const b = sample(v, ctx, w, h, pin);
    if (!changed(a, b)) return b;
    a = b;
  }
  return a;
}

function changed(a: Uint8ClampedArray, b: Uint8ClampedArray): boolean {
  let n = 0;
  for (let i = 0; i < a.length; i += 3) {
    if (Math.abs(a[i] - b[i]) > PIXEL_DELTA || Math.abs(a[i + 1] - b[i + 1]) > PIXEL_DELTA || Math.abs(a[i + 2] - b[i + 2]) > PIXEL_DELTA) n++;
  }
  return n > (a.length / 3) * CHANGED_SHARE;
}

/** The stretch of the video around at, in seconds, during which the part of the frame
 *  around pin (or the whole frame without one) looks as it does at at: searched backwards and
 *  forwards, at most span seconds each way. Rejects when the frames cannot be read; callers
 *  then fall back to the step markers. */
export async function sceneRange(url: string, at: number, pin: Pin | null, span = 120, signal?: AbortSignal): Promise<{ start: number; end: number }> {
  const v = document.createElement("video");
  v.muted = true;
  v.playsInline = true;
  v.preload = "auto";
  v.src = url;
  try {
    await loaded(v);
    if (!isFinite(v.duration)) await seek(v, 1e101, signal); // WebM recordings without a duration
    const duration = isFinite(v.duration) ? v.duration : at + span;
    const w = WIDTH;
    const h = Math.max(1, Math.round((WIDTH * (v.videoHeight || 9)) / (v.videoWidth || 16)));
    const canvas = document.createElement("canvas");
    canvas.width = w;
    canvas.height = h;
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    if (!ctx) throw new Error("no canvas");
    await seek(v, 0, signal);
    await seek(v, at, signal);
    const ref = await settled(v, ctx, w, h, pin);
    // Walks from at towards limit and returns the last time that still looks the same.
    const walk = async (limit: number): Promise<number> => {
      const dir = Math.sign(limit - at);
      if (dir === 0) return at;
      const step = Math.max(MIN_STEP, Math.abs(limit - at) / MAX_SAMPLES);
      let last = at;
      for (let t = at + dir * step; dir > 0 ? t < limit : t > limit; t += dir * step) {
        await seek(v, t, signal);
        // A change is confirmed on a settled frame, so a late frame neither ends nor hides it.
        if (changed(ref, sample(v, ctx, w, h, pin)) && changed(ref, await settled(v, ctx, w, h, pin))) return last;
        last = t;
      }
      return limit;
    };
    const end = await walk(Math.min(duration, at + span));
    const start = await walk(Math.max(0, at - span));
    return { start, end };
  } finally {
    v.removeAttribute("src");
    v.load();
  }
}
