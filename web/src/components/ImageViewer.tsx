import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { comments as api } from "../api";
import type { Comment } from "../gen/prova/v1/comment_pb";
import type { Evidence } from "../gen/prova/v1/evidence_pb";
import type { ProofStep } from "../gen/prova/v1/proof_pb";
import { DataSource } from "../gen/prova/v1/evidence_pb";
import { sourceLabel } from "../format";
import { Composer, Thread } from "./Comments";
import { openModal, StatusBadge } from "./ui";

type View = { s: number; x: number; y: number };
type Size = { w: number; h: number };
type Fit = "fit" | "width" | null;

const PAD = 16; // space kept around a fitted image
const MAX = 8; // largest zoom, in image pixels per screen pixel
const STEP = 1.25; // one press of zoom in or out

const clampNum = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

/** Keeps the image on screen: centred on an axis where it is smaller than the stage,
 *  otherwise never pulled past its edges. */
function clampView(v: View, img: Size, stage: Size): View {
  const w = img.w * v.s;
  const h = img.h * v.s;
  const x = w + 2 * PAD <= stage.w ? (stage.w - w) / 2 : clampNum(v.x, stage.w - w - PAD, PAD);
  const y = h + 2 * PAD <= stage.h ? (stage.h - h) / 2 : clampNum(v.y, stage.h - h - PAD, PAD);
  return { s: v.s, x, y };
}

function fitScale(mode: "fit" | "width", img: Size, stage: Size): number {
  const sw = (stage.w - 2 * PAD) / img.w;
  const sh = (stage.h - 2 * PAD) / img.h;
  // Small images are enlarged at most twice, so they stay sharp enough to read.
  return Math.max(0.02, Math.min(mode === "width" ? sw : Math.min(sw, sh), 2));
}

/** Tall screenshots (full pages) are unreadable when the whole of them fits the screen, so
 *  they open fitted to the width, at the top. */
function autoFit(img: Size, stage: Size): "fit" | "width" {
  return fitScale("fit", img, stage) < fitScale("width", img, stage) * 0.55 ? "width" : "fit";
}

/** How screenshots open, chosen by the person in this browser: "fit", "width", or unset (auto). */
const FIT_KEY = "prova.viewer.fit";
const ASK_KEY = "prova.viewer.fit.noask";
const store = {
  get: (k: string) => {
    try {
      return localStorage.getItem(k);
    } catch {
      return null;
    }
  },
  set: (k: string, v: string) => {
    try {
      localStorage.setItem(k, v);
    } catch {
      /* private mode: the choice lasts until the page closes */
    }
  },
};
const savedFit = (): "fit" | "width" | null => {
  const v = store.get(FIT_KEY);
  return v === "fit" || v === "width" ? v : null;
};
// Modes already answered "Not now" for, until the page reloads.
const declined = new Set<string>();

/** A click moves the pointer a little, more so on a trackpad; past this it is a drag. */
const CLICK_SLOP = 6;

const mod = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘" : "Ctrl";

const typing = (t: EventTarget | null) => t instanceof HTMLElement && (t.closest("textarea, input, select") !== null || t.isContentEditable);

/** Full-screen screenshot viewer: fits the image to the screen, zooms continuously (buttons,
 *  wheel, pinch, keyboard) and pans by dragging; comments are pinned to points on the image
 *  in relative coordinates, so they stay put at any zoom. */
export function ImageViewer({ shots, index, label, onIndex, onClose, proofId, threads, onChange, focus, steps = [] }: {
  shots: Evidence[];
  index: number;
  label: (e: Evidence) => string;
  onIndex: (i: number) => void;
  onClose: () => void;
  proofId: string;
  /** Every comment thread of the proof; the viewer shows the current image's. */
  threads: Comment[];
  onChange: () => void;
  /** A thread to show when the viewer opens. */
  focus?: string;
  /** The proof's steps: the bar shows the current screenshot's step and moves between steps. */
  steps?: ProofStep[];
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const e = shots[index];
  // The loaded image's size, with the evidence it belongs to (a stale one is never placed).
  const [img, setImg] = useState<(Size & { id: string }) | null>(null);
  const [stage, setStage] = useState<Size>({ w: 0, h: 0 });
  const [view, setView] = useState<View>({ s: 1, x: 0, y: 0 });
  const [fit, setFit] = useState<Fit>(null);
  const [draft, setDraft] = useState<{ x: number; y: number } | null>(null);
  const [selected, setSelected] = useState<string | undefined>(focus);
  const [panel, setPanel] = useState(() => window.innerWidth >= 1100);
  const [showResolved, setShowResolved] = useState(false);
  const focusPending = useRef(focus);
  // After Fit or Width is pressed: asks whether screenshots should open that way next time.
  const [askFit, setAskFit] = useState<"fit" | "width" | null>(null);
  const [noAsk, setNoAsk] = useState(false);
  // Shown until the first comment box or zoom, so people learn the controls.
  const [hint, setHint] = useState(true);
  useEffect(() => {
    if (draft || (img && fit === null)) setHint(false);
  }, [draft, fit, img]);
  // Holding Space shows the hand: dragging pans without opening a comment.
  const [space, setSpace] = useState(false);
  const [dragging, setDragging] = useState(false);
  useEffect(() => {
    const down = (k: KeyboardEvent) => k.code === "Space" && !typing(k.target) && (k.preventDefault(), setSpace(true));
    const up = (k: KeyboardEvent) => k.code === "Space" && setSpace(false);
    window.addEventListener("keydown", down);
    window.addEventListener("keyup", up);
    return () => (window.removeEventListener("keydown", down), window.removeEventListener("keyup", up));
  }, []);

  // Latest values for the event handlers attached outside React.
  const live = useRef({ view, img, stage });
  live.current = { view, img, stage };

  const mine = threads.filter((t) => t.evidenceId === e?.id);
  const visible = mine.filter((t) => showResolved || !t.resolved || t.id === selected);
  const pinned = visible.filter((t) => t.pin);
  const resolvedCount = mine.filter((t) => t.resolved).length;

  useEffect(() => {
    const d = dialog.current;
    openModal(d, false);
    // The screenshot takes the focus, so the first click on it acts and keys zoom it.
    stageRef.current?.focus({ preventScroll: true });
  }, []);

  // The evidence whose first view has been set: later loads of the same image (a refreshed
  // signed link) keep the zoom and position the person chose.
  const placed = useRef<string | null>(null);

  // A new image starts unmeasured, fitted once it loads.
  useEffect(() => {
    setImg(null);
    setDraft(null);
    setFit(null);
    if (!focusPending.current) setSelected(undefined);
  }, [index]);

  useLayoutEffect(() => {
    const el = stageRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setStage({ w: el.clientWidth, h: el.clientHeight }));
    ro.observe(el);
    setStage({ w: el.clientWidth, h: el.clientHeight });
    return () => ro.disconnect();
  }, []);

  const applyFit = useCallback((mode: "fit" | "width", im: Size, st: Size) => {
    const s = fitScale(mode, im, st);
    setView(clampView({ s, x: (st.w - im.w * s) / 2, y: PAD }, im, st));
    setFit(mode);
  }, []);

  // The first view of an image waits for both its size and the stage's: the stage measures
  // 0 × 0 until the dialog is shown, and fitting to that zoomed comment pins to 8%.
  useEffect(() => {
    if (!e || !img || img.id !== e.id || stage.w === 0 || stage.h === 0 || placed.current === e.id) return;
    placed.current = e.id;
    const t = focusPending.current ? threads.find((x) => x.id === focusPending.current) : undefined;
    focusPending.current = undefined;
    if (t?.pin) {
      setSelected(t.id);
      setPanel(true);
      centerOn(t, img, stage);
    } else applyFit(savedFit() ?? autoFit(img, stage), img, stage);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [e?.id, img, stage.w, stage.h]);

  // Keep a fitted image fitted when the window or the panel changes the stage size.
  useEffect(() => {
    if (!img || stage.w === 0 || placed.current !== img.id) return;
    if (fit) applyFit(fit, img, stage);
    else setView((v) => clampView(v, img, stage));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [stage.w, stage.h]);

  const centerOn = useCallback((t: Comment, im: Size, st: Size) => {
    if (!t.pin) return;
    const base = fitScale("fit", im, st);
    const s = clampNum(Math.max(base * 2, Math.min(1, base * 4)), base, MAX);
    setView(clampView({ s, x: st.w / 2 - t.pin.x * im.w * s, y: st.h / 2 - t.pin.y * im.h * s }, im, st));
    setFit(null);
  }, []);

  const onLoad = (el: HTMLImageElement, id: string) => {
    const im = { id, w: el.naturalWidth || 1, h: el.naturalHeight || 1 };
    setImg((prev) => (prev && prev.id === im.id && prev.w === im.w && prev.h === im.h ? prev : im));
  };

  const zoomAt = useCallback((factor: number, cx: number, cy: number) => {
    const { view: v, img: im, stage: st } = live.current;
    if (!im) return;
    const min = Math.min(fitScale("fit", im, st), 1) * 0.5;
    const s = clampNum(v.s * factor, min, MAX);
    const k = s / v.s;
    setView(clampView({ s, x: cx - (cx - v.x) * k, y: cy - (cy - v.y) * k }, im, st));
    setFit(null);
  }, []);
  const zoomCenter = (factor: number) => zoomAt(factor, stage.w / 2, stage.h / 2);
  const actualSize = () => img && zoomAt(1 / view.s, stage.w / 2, stage.h / 2);
  const fitTo = (mode: "fit" | "width") => img && applyFit(mode, img, stage);
  // The buttons (not the keys) offer to make the mode the default, unless it already is or
  // the person asked not to be asked.
  const pressFit = (mode: "fit" | "width") => {
    fitTo(mode);
    if (savedFit() === mode || declined.has(mode) || store.get(ASK_KEY)) return setAskFit(null);
    setNoAsk(false);
    setAskFit(mode);
  };
  const answerFit = (yes: boolean) => {
    if (!askFit) return;
    if (yes) store.set(FIT_KEY, askFit);
    else declined.add(askFit);
    if (noAsk) store.set(ASK_KEY, "1");
    setAskFit(null);
  };

  // Like Figma and Canva: scrolling (two fingers, or the mouse wheel) pans, Shift + wheel pans
  // sideways; Ctrl or Cmd + scroll and trackpad pinch zoom at the pointer. Listening on the
  // whole viewer keeps the browser from zooming the page; attached by hand because React's
  // wheel listener is passive.
  useEffect(() => {
    const d = dialog.current;
    const el = stageRef.current;
    if (!d || !el) return;
    const wheel = (w: WheelEvent) => {
      const onStage = el.contains(w.target as Node);
      const zoom = w.ctrlKey || w.metaKey;
      if (!zoom && !onStage) return; // the comments panel scrolls as usual
      w.preventDefault();
      if (gestureScale.current !== null) return; // Safari's pinch arrives as gesture events
      const r = el.getBoundingClientRect();
      const inside = onStage && w.clientX >= r.left && w.clientX <= r.right;
      const cx = inside ? w.clientX - r.left : r.width / 2;
      const cy = inside ? w.clientY - r.top : r.height / 2;
      const unit = w.deltaMode === 1 ? 33 : w.deltaMode === 2 ? r.height : 1;
      const dx = w.deltaX * unit;
      const dy = w.deltaY * unit;
      if (zoom) return zoomAt(Math.exp(-clampNum(dy, -40, 40) * 0.006), cx, cy);
      const { view: v, img: im, stage: st } = live.current;
      if (!im) return;
      const [px, py] = w.shiftKey && dx === 0 ? [dy, 0] : [dx, dy];
      setView(clampView({ s: v.s, x: v.x - px, y: v.y - py }, im, st));
      setFit(null);
    };
    // Safari reports trackpad pinch as gesture events with a running scale.
    const gstart = (g: Event) => {
      g.preventDefault();
      gestureScale.current = 1;
    };
    const gchange = (g: Event) => {
      g.preventDefault();
      const ge = g as Event & { scale: number; clientX: number; clientY: number };
      const prev = gestureScale.current ?? 1;
      gestureScale.current = ge.scale;
      const r = el.getBoundingClientRect();
      zoomAt(ge.scale / prev, clampNum(ge.clientX - r.left, 0, r.width), clampNum(ge.clientY - r.top, 0, r.height));
    };
    const gend = (g: Event) => {
      g.preventDefault();
      gestureScale.current = null;
    };
    d.addEventListener("wheel", wheel, { passive: false });
    d.addEventListener("gesturestart", gstart);
    d.addEventListener("gesturechange", gchange);
    d.addEventListener("gestureend", gend);
    return () => {
      d.removeEventListener("wheel", wheel);
      d.removeEventListener("gesturestart", gstart);
      d.removeEventListener("gesturechange", gchange);
      d.removeEventListener("gestureend", gend);
    };
  }, [zoomAt]);

  // A click on the screenshot opens a comment box at that spot; dragging pans; two fingers
  // pinch-zoom.
  const gestureScale = useRef<number | null>(null);
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const gesture = useRef<{ start: View; ax: number; ay: number; dist: number; moved: boolean } | null>(null);
  // Where the press started on screen, to tell a click from a drag.
  const press = useRef<{ x: number; y: number } | null>(null);
  const local = (ev: { clientX: number; clientY: number }) => {
    const r = stageRef.current!.getBoundingClientRect();
    return { x: ev.clientX - r.left, y: ev.clientY - r.top };
  };
  const startGesture = () => {
    const pts = [...pointers.current.values()];
    const ax = pts.reduce((a, p) => a + p.x, 0) / pts.length;
    const ay = pts.reduce((a, p) => a + p.y, 0) / pts.length;
    const dist = pts.length > 1 ? Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y) : 0;
    gesture.current = { start: live.current.view, ax, ay, dist, moved: gesture.current?.moved ?? false };
  };
  const onPointerDown = (ev: React.PointerEvent) => {
    if (ev.button !== 0 || (ev.target as HTMLElement).closest("button, a, .pin-draft, .viewer-pop")) return;
    // A new primary pointer means every earlier one has ended, even if the browser never
    // said so (a lost pointerup would otherwise turn the next click into a two-finger gesture).
    if (ev.isPrimary) {
      pointers.current.clear();
      gesture.current = null;
      press.current = { x: ev.clientX, y: ev.clientY };
    }
    setAskFit(null);
    try {
      stageRef.current!.setPointerCapture(ev.pointerId);
    } catch {
      /* the pointer is already gone */
    }
    pointers.current.set(ev.pointerId, local(ev));
    startGesture();
  };
  const onPointerMove = (ev: React.PointerEvent) => {
    const g = gesture.current;
    if (!g || !pointers.current.has(ev.pointerId) || !img) return;
    pointers.current.set(ev.pointerId, local(ev));
    const pts = [...pointers.current.values()];
    const ax = pts.reduce((a, p) => a + p.x, 0) / pts.length;
    const ay = pts.reduce((a, p) => a + p.y, 0) / pts.length;
    const p0 = press.current;
    if (!g.moved && (pts.length > 1 || (p0 && Math.hypot(ev.clientX - p0.x, ev.clientY - p0.y) > CLICK_SLOP))) {
      g.moved = true;
      setDragging(true);
    }
    if (!g.moved) return;
    let s = g.start.s;
    if (pts.length > 1 && g.dist > 0) {
      g.moved = true;
      const min = Math.min(fitScale("fit", img, stage), 1) * 0.5;
      s = clampNum(g.start.s * (Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y) / g.dist), min, MAX);
    }
    // The image point that was under the gesture's centre stays under it.
    const ix = (g.ax - g.start.x) / g.start.s;
    const iy = (g.ay - g.start.y) / g.start.s;
    setView(clampView({ s, x: ax - ix * s, y: ay - iy * s }, img, stage));
    if (g.moved) setFit(null);
  };
  const onLostCapture = (ev: React.PointerEvent) => {
    // Some browsers drop the capture without a pointerup; forget the pointer either way.
    if (pointers.current.delete(ev.pointerId) && pointers.current.size === 0) {
      gesture.current = null;
      setDragging(false);
    }
  };
  const onPointerUp = (ev: React.PointerEvent) => {
    if (!pointers.current.has(ev.pointerId)) return;
    const g = gesture.current;
    const single = pointers.current.size === 1;
    pointers.current.delete(ev.pointerId);
    if (pointers.current.size > 0) {
      startGesture();
      return;
    }
    gesture.current = null;
    setDragging(false);
    if (!single || g?.moved || space || !img) return;
    const p = local(ev);
    const x = (p.x - view.x) / (img.w * view.s);
    const y = (p.y - view.y) / (img.h * view.s);
    const inside = x >= 0 && x <= 1 && y >= 0 && y <= 1;
    // Like Figma: a click while a comment box is open closes it; the next click opens one.
    if (draft || selected || !inside) {
      setDraft(null);
      setSelected(undefined);
    } else setDraft({ x, y });
  };

  // Keyboard: + and - zoom (also Cmd or Ctrl with + - 0, which zoom the screenshot instead of
  // the page, as in Figma), 0 fits, 1 is actual size, W fits the width, arrows move between
  // screenshots.
  useEffect(() => {
    const key = (k: KeyboardEvent) => {
      const c = { w: live.current.stage.w / 2, h: live.current.stage.h / 2 };
      if ((k.metaKey || k.ctrlKey) && !k.altKey) {
        const z = k.key === "+" || k.key === "=" ? STEP : k.key === "-" || k.key === "_" ? 1 / STEP : k.key === "0" ? 0 : -1;
        if (z < 0) return;
        k.preventDefault();
        if (z === 0) {
          if (live.current.img) applyFit("fit", live.current.img, live.current.stage);
        } else zoomAt(z, c.w, c.h);
        return;
      }
      if (typing(k.target) || k.metaKey || k.ctrlKey || k.altKey) return;
      switch (k.key) {
        case "+":
        case "=":
          zoomAt(STEP, c.w, c.h);
          break;
        case "-":
        case "_":
          zoomAt(1 / STEP, c.w, c.h);
          break;
        case "0":
          if (live.current.img) applyFit("fit", live.current.img, live.current.stage);
          break;
        case "1":
          zoomAt(1 / live.current.view.s, c.w, c.h);
          break;
        case "w":
        case "W":
          if (live.current.img) applyFit("width", live.current.img, live.current.stage);
          break;
        case "ArrowRight":
          if (shots.length > 1) onIndex((index + 1) % shots.length);
          break;
        case "ArrowLeft":
          if (shots.length > 1) onIndex((index - 1 + shots.length) % shots.length);
          break;
        default:
          return;
      }
      k.preventDefault();
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [zoomAt, applyFit, shots.length, index, onIndex]);

  const select = (t: Comment) => {
    setSelected(t.id);
    setDraft(null);
    setPanel(true);
    if (t.pin && img) {
      // Bring the pin into view without changing the zoom when it is off screen.
      const px = view.x + t.pin.x * img.w * view.s;
      const py = view.y + t.pin.y * img.h * view.s;
      if (px < 40 || py < 40 || px > stage.w - 40 || py > stage.h - 40) {
        setView(clampView({ s: view.s, x: stage.w / 2 - t.pin.x * img.w * view.s, y: stage.h / 2 - t.pin.y * img.h * view.s }, img, stage));
        setFit(null);
      }
    }
    requestAnimationFrame(() => document.getElementById(`comment-${t.id}`)?.scrollIntoView({ block: "nearest", behavior: "smooth" }));
  };

  const saveDraft = async (body: string) => {
    if (!draft || !e) return;
    const res = await api.addComment({ proofId, evidenceId: e.id, pin: { x: draft.x, y: draft.y }, body });
    setDraft(null);
    if (res.comment) setSelected(res.comment.id);
    setPanel(true);
    onChange();
  };

  if (!e) return null;
  const go = (d: number) => onIndex((index + d + shots.length) % shots.length);
  const at = (p: { x: number; y: number }) => (img ? { left: view.x + p.x * img.w * view.s, top: view.y + p.y * img.h * view.s } : { left: 0, top: 0 });
  const pct = Math.round(view.s * 100);
  const synthetic = e.dataSource === DataSource.SYNTHETIC;
  const stepNo = e.step >= 1 && e.step <= steps.length ? e.step : 0;
  const step = stepNo ? steps[stepNo - 1] : undefined;
  // Steps that have a screenshot, in order, for the step picker.
  const stepList = [...new Set(shots.map((s) => s.step).filter((n) => n >= 1 && n <= steps.length))].sort((a, b) => a - b);

  return (
    <dialog
      ref={dialog}
      tabIndex={-1}
      className="lightbox viewer"
      aria-label={e.title || "Screenshot"}
      onClose={onClose}
      onCancel={(c) => {
        // Escape first drops a comment being placed, then leaves comment mode, then closes.
        if (askFit) {
          c.preventDefault();
          setAskFit(null);
        } else if (draft) {
          c.preventDefault();
          setDraft(null);
        }
      }}
    >
      <div className="lightbox-bar viewer-bar">
        <div className="viewer-title">
          {shots.length > 1 && (
            <div className="shot-nav" role="group" aria-label="Screenshots">
              <button type="button" onClick={() => go(-1)} aria-label="Previous screenshot" title="Previous screenshot (←)">
                ‹
              </button>
              <span className="muted small nowrap" aria-live="polite">
                {index + 1} / {shots.length}
              </span>
              <button type="button" onClick={() => go(1)} aria-label="Next screenshot" title="Next screenshot (→)">
                ›
              </button>
            </div>
          )}
          {stepList.length > 1 ? (
            <select
              className="step-pick"
              value={stepNo || ""}
              onChange={(c) => {
                const i = shots.findIndex((s) => s.step === Number(c.target.value));
                if (i >= 0) onIndex(i);
              }}
              aria-label="Go to step"
            >
              {!stepNo && <option value="">{label(e)}</option>}
              {stepList.map((n) => (
                <option key={n} value={n}>
                  Step {n} of {steps.length}: {steps[n - 1].action}
                </option>
              ))}
            </select>
          ) : (
            <span className="lightbox-label">{stepNo ? `Step ${stepNo} of ${steps.length}` : label(e)}</span>
          )}
          <span className="strong" title={e.title}>{e.title}</span>
          <span className={`badge ${synthetic ? "synthetic" : "sensitive"}`}>{sourceLabel[e.dataSource]}</span>
        </div>
        <div className="zoom-wrap">
        <div className="zoom-controls" role="group" aria-label="Zoom">
          <button type="button" className="zoom-btn" onClick={() => zoomCenter(1 / STEP)} aria-label="Zoom out" title="Zoom out (−)">
            −
          </button>
          <button type="button" className="zoom-pct" onClick={actualSize} title="Actual size (1)" aria-label={`Zoom ${pct}%, show actual size`}>
            {pct}%
          </button>
          <button type="button" className="zoom-btn" onClick={() => zoomCenter(STEP)} aria-label="Zoom in" title="Zoom in (+)">
            +
          </button>
          <button type="button" className={`zoom-text ${fit === "fit" ? "on" : ""}`} onClick={() => pressFit("fit")} title="Fit to screen (0)" aria-pressed={fit === "fit"}>
            Fit
          </button>
          <button type="button" className={`zoom-text width ${fit === "width" ? "on" : ""}`} onClick={() => pressFit("width")} title="Fit width (W)" aria-pressed={fit === "width"}>
            Width
          </button>
        </div>
        {askFit && (
          <div className="fit-ask" role="dialog" aria-label="Default zoom">
            <p>Open screenshots at <strong>{askFit === "width" ? "full width" : "fit to screen"}</strong> from now on?</p>
            <div className="fit-ask-actions">
              <button type="button" className="button small primary" onClick={() => answerFit(true)} autoFocus>
                Make default
              </button>
              <button type="button" className="button small" onClick={() => answerFit(false)}>
                Not now
              </button>
            </div>
            <label className="check small">
              <input type="checkbox" checked={noAsk} onChange={(c) => setNoAsk(c.target.checked)} /> Don't ask again
            </label>
          </div>
        )}
        </div>
        <div className="viewer-actions">
          <button type="button" className={`button small ${panel ? "on" : ""}`} onClick={() => setPanel(!panel)} aria-pressed={panel} title="Show the comments on this screenshot">
            <BubbleIcon />
            <span className="hide-sm">Comments</span>
            <span className="comment-count" aria-label={`${mine.filter((t) => !t.resolved).length} open`}>
              {mine.filter((t) => !t.resolved).length}
            </span>
          </button>
        </div>
      </div>
      {step && (
        <div className="viewer-step">
          {step.status !== 0 && <StatusBadge status={step.status} />}
          <span className="viewer-step-action">{step.action}</span>
          {step.expected && (
            <span>
              <span className="muted">Expected</span> {step.expected}
            </span>
          )}
          {step.actual && (
            <span>
              <span className="muted">Actual</span> {step.actual}
            </span>
          )}
        </div>
      )}
      <div className="viewer-body">
        <div
          ref={stageRef}
          className={`viewer-stage ${space || dragging ? "panning" : ""} ${dragging ? "dragging" : ""}`}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerCancel={onPointerUp}
          onLostPointerCapture={onLostCapture}
          tabIndex={-1}
          aria-label="Screenshot: click to comment"
        >
          <div
            className="viewer-canvas"
            style={{
              width: img?.w,
              height: img?.h,
              transform: `translate(${view.x}px, ${view.y}px) scale(${view.s})`,
              visibility: img ? "visible" : "hidden",
            }}
          >
            <img key={e.id} src={e.url} alt={e.title || "Screenshot"} draggable={false} onLoad={(ev) => onLoad(ev.currentTarget, e.id)} />
          </div>
          {img &&
            pinned.map((t) => (
              <button
                key={t.id}
                type="button"
                className={`pin ${t.resolved ? "resolved" : ""} ${t.id === selected ? "selected" : ""}`}
                style={at(t.pin!)}
                onClick={() => select(t)}
                title={t.body}
                aria-label={`Comment ${t.number}: ${t.body}`}
              >
                {t.number}
              </button>
            ))}
          {img && draft && (
            <>
              <span className="pin pin-draft" style={at(draft)} aria-hidden>
                +
              </span>
              <div className="viewer-pop" style={popAt(at(draft), stage)}>
                <Composer placeholder="Comment on this spot…" autoFocus onCancel={() => setDraft(null)} submit={saveDraft} />
              </div>
            </>
          )}
          {hint && !draft && (
            <div className="viewer-hint">Click the screenshot to comment · scroll to move · {mod} + scroll or pinch to zoom</div>
          )}
        </div>
        {panel && (
          <aside className="viewer-panel" aria-label="Comments on this screenshot">
            <div className="viewer-panel-head">
              <strong>Comments</strong>
              <span className="muted small">on this screenshot</span>
              <span className="spacer" />
              <button type="button" className="link small" onClick={() => setPanel(false)} aria-label="Hide comments">
                Hide
              </button>
            </div>
            {resolvedCount > 0 && (
              <label className="check small">
                <input type="checkbox" checked={showResolved} onChange={(c) => setShowResolved(c.target.checked)} /> Show {resolvedCount} resolved
              </label>
            )}
            {visible.length === 0 && (
              <p className="muted small">
                {mine.length ? "Every comment here is resolved." : "No comments yet. Click a spot on the screenshot to comment on it; a comment written below is about the whole screenshot."}
              </p>
            )}
            <div className="thread-list">
              {visible.map((t) => (
                <Thread
                  key={t.id}
                  t={t}
                  onChange={onChange}
                  active={t.id === selected}
                  onSelect={() => select(t)}
                  image={t.pin ? undefined : <span className="thread-scope">Whole screenshot</span>}
                />
              ))}
            </div>
            <Composer placeholder="Comment on the whole screenshot…" submit={(body) => api.addComment({ proofId, evidenceId: e.id, body }).then(onChange)} />
          </aside>
        )}
      </div>
      {/* Close sits alone at the bottom, large, away from the top-right corner where it was
          easy to hit by mistake; the original image is a plain link at the other end. */}
      <div className="viewer-foot">
        <a className="viewer-original" href={e.url} target="_blank" rel="noreferrer">
          View original image ↗
        </a>
        <button type="button" className="button viewer-close" onClick={() => dialog.current?.close()} title="Close (Esc)">
          Close
        </button>
      </div>
    </dialog>
  );
}

/** Places the comment box beside its pin, inside the stage. */
function popAt(p: { left: number; top: number }, stage: Size): React.CSSProperties {
  const w = Math.min(300, stage.w - 24);
  const h = 170;
  if (stage.w - p.left - 30 >= w || p.left - w - 12 >= 12) {
    // Beside the pin, on whichever side has room.
    const left = stage.w - p.left - 30 >= w ? p.left + 18 : p.left - w - 12;
    return { left, top: clampNum(p.top - 20, 12, Math.max(12, stage.h - h)), width: w };
  }
  // Narrow screens: below the pin, or above it when it sits low, so the pin stays visible.
  const top = p.top + 12 + h <= stage.h ? p.top + 12 : Math.max(12, p.top - 40 - h);
  return { left: clampNum(p.left - w / 2, 12, Math.max(12, stage.w - w - 12)), top, width: w };
}

function BubbleIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round" aria-hidden>
      <path d="M2.5 3.5h11v7h-6l-3 2.5v-2.5h-2z" />
    </svg>
  );
}
