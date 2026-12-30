import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { comments as api } from "../api";
import type { Comment } from "../gen/prova/v1/comment_pb";
import { CaptionKind, DataSource, type Evidence } from "../gen/prova/v1/evidence_pb";
import type { ProofStep } from "../gen/prova/v1/proof_pb";
import { clock, rangeLabel, sourceLabel } from "../format";
import { sceneRange } from "../sceneChange";
import { Composer, Thread } from "./Comments";
import { openModal, StatusBadge } from "./ui";

/** A step marker in seconds. */
type Marker = { s: number; title: string; step: number };
/** A subtitle, in seconds: shown until the next one starts, the last until the video ends. */
type Caption = { s: number; kind: CaptionKind; text: string };
type Size = { w: number; h: number };
/** A comment being placed: where on the frame, and the stretch of video it covers. */
type Draft = { x: number; y: number; at: number; start: number; end: number; how: "finding" | "scene" | "marker" | "manual" };

const RATES = [0.25, 0.5, 1, 1.5, 2];
const RATE_KEY = "prova.video.rate";
const FRAME = 1 / 30; // one frame at the usual screen-recording rate
const NEAR = 0.05; // seconds: a time this close to a marker counts as at it
/** A comment without a detectable change still needs a stretch long enough to notice. */
const MIN_SPAN = 1;

// Keys go to text fields; on a checkbox or a button, Space still plays and pauses.
const typing = (t: EventTarget | null) =>
  t instanceof HTMLElement && (t.closest('textarea, select, input:not([type="checkbox"]):not([type="radio"]):not([type="button"])') !== null || t.isContentEditable);
const sec = (ms: bigint | number) => Number(ms) / 1000;
const ms = (s: number) => BigInt(Math.max(0, Math.round(s * 1000)));

// The hint about clicking and keys sits under the controls, never over the video, and stays
// hidden once someone closes it. Phones get the tap hint only: they have no keyboard.
const HINT_KEY = "prova.videoHint";
const touch = () => typeof matchMedia === "function" && matchMedia("(hover: none) and (pointer: coarse)").matches;
const hintWanted = () => {
  try {
    return localStorage.getItem(HINT_KEY) !== "hidden";
  } catch {
    return true;
  }
};

const savedRate = () => {
  try {
    const r = Number(localStorage.getItem(RATE_KEY));
    return RATES.includes(r) ? r : 1;
  } catch {
    return 1;
  }
};

// Subtitles are on until someone turns them off (remembered in the browser).
const CAPTIONS_KEY = "prova.video.captions";
const captionsWanted = () => {
  try {
    return localStorage.getItem(CAPTIONS_KEY) !== "off";
  } catch {
    return true;
  }
};
const captionLabel: Record<CaptionKind, string> = {
  [CaptionKind.UNSPECIFIED]: "",
  [CaptionKind.GOAL]: "Goal",
  [CaptionKind.ACTION]: "Next",
  [CaptionKind.EXPECT]: "Expected",
  [CaptionKind.PROBLEM]: "Not as expected",
};

/** Full-screen video viewer for reviewing a recorded flow: the agent's step markers on a
 *  timeline and in a list, jumping between steps, playback speed, frame by frame, pausing at
 *  each step, and comments pinned to a spot on the frame for a stretch of the video. A
 *  comment's bubble shows for as long as that part of the screen stays the same. */
export function VideoViewer({ videos, index, onIndex, onClose, label, proofId, threads, onChange, focus, start, steps = [] }: {
  videos: Evidence[];
  index: number;
  onIndex: (i: number) => void;
  onClose: () => void;
  label: (e: Evidence) => string;
  proofId: string;
  /** Every comment thread of the proof; the viewer shows the current video's. */
  threads: Comment[];
  onChange: () => void;
  /** A thread to show when the viewer opens. */
  focus?: string;
  /** Where to start, in seconds, when not opening on a thread (a step marker). */
  start?: number;
  steps?: ProofStep[];
}) {
  const e = videos[index];
  const dialog = useRef<HTMLDialogElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const videoRef = useRef<HTMLVideoElement>(null);
  const [stage, setStage] = useState<Size>({ w: 0, h: 0 });
  const [size, setSize] = useState<Size | null>(null);
  const [t, setT] = useState(0);
  const [duration, setDuration] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [rate, setRateState] = useState(savedRate);
  const [stopAtSteps, setStopAtSteps] = useState(false);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [selected, setSelected] = useState<string | undefined>(focus);
  const [panel, setPanel] = useState(() => window.innerWidth >= 1100);
  const [showResolved, setShowResolved] = useState(false);
  const [hint, setHint] = useState(hintWanted);
  const closeHint = () => {
    setHint(false);
    try {
      localStorage.setItem(HINT_KEY, "hidden");
    } catch {
      /* private mode: hidden for this visit only */
    }
  };
  const [captionsOn, setCaptionsOnState] = useState(captionsWanted);
  const setCaptionsOn = (on: boolean) => {
    setCaptionsOnState(on);
    try {
      localStorage.setItem(CAPTIONS_KEY, on ? "on" : "off");
    } catch {
      /* private mode: for this visit only */
    }
  };
  const focusPending = useRef(focus);
  const finding = useRef<AbortController | null>(null);
  // The search for the draft's stretch, so a comment saved before it ends still gets it.
  const found = useRef<Promise<{ start: number; end: number } | undefined>>(undefined);

  const markers: Marker[] = useMemo(
    () => (e?.markers ?? []).map((m) => ({ s: sec(m.startMs), title: m.title, step: m.step })).sort((a, b) => a.s - b.s),
    [e],
  );
  const captions: Caption[] = useMemo(
    () => (e?.captions ?? []).map((c) => ({ s: sec(c.startMs), kind: c.kind, text: c.text })).sort((a, b) => a.s - b.s),
    [e],
  );
  // The first one (the goal) shows from the very start, also before the video plays.
  const caption = captions.reduce((acc, c, i) => (c.s <= t + NEAR ? i : acc), 0);
  // The side panel reads as a script: subtitles and steps in the order they happen.
  const script = useMemo(
    () =>
      [...captions.map((c, i) => ({ s: c.s, i, caption: c })), ...markers.map((m, i) => ({ s: m.s, i, marker: m }))].sort((a, b) => a.s - b.s) as (
        | { s: number; i: number; caption: Caption; marker?: undefined }
        | { s: number; i: number; marker: Marker; caption?: undefined }
      )[],
    [captions, markers],
  );
  const mine = threads.filter((x) => x.evidenceId === e?.id);
  const visible = mine.filter((x) => showResolved || !x.resolved || x.id === selected);
  const resolvedCount = mine.filter((x) => x.resolved).length;
  const openCount = mine.filter((x) => !x.resolved).length;
  const inRange = (x: Comment) => !!x.timeRange && t >= sec(x.timeRange.startMs) - NEAR && t <= sec(x.timeRange.endMs) + NEAR;
  const current = markers.reduce((acc, m, i) => (m.s <= t + NEAR ? i : acc), -1);
  const marker = current >= 0 ? markers[current] : undefined;
  const step = marker && marker.step >= 1 && marker.step <= steps.length ? steps[marker.step - 1] : undefined;

  useEffect(() => {
    openModal(dialog.current, false);
    stageRef.current?.focus({ preventScroll: true });
  }, []);

  useLayoutEffect(() => {
    const el = stageRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setStage({ w: el.clientWidth, h: el.clientHeight }));
    ro.observe(el);
    setStage({ w: el.clientWidth, h: el.clientHeight });
    return () => ro.disconnect();
  }, []);

  // A new video starts at its beginning, paused.
  useEffect(() => {
    setSize(null);
    setDraft(null);
    setT(0);
    setPlaying(false);
    if (!focusPending.current) setSelected(undefined);
  }, [index]);

  useEffect(() => {
    if (draft || selected) setHint(false);
  }, [draft, selected]);
  useEffect(() => () => finding.current?.abort(), []);

  const v = () => videoRef.current;
  const seek = useCallback((s: number) => {
    const el = videoRef.current;
    if (!el) return;
    const d = el.duration || 0;
    el.currentTime = Math.max(0, d ? Math.min(d, s) : s);
    setT(el.currentTime);
  }, []);
  const pause = () => v()?.pause();
  const toggle = () => {
    const el = v();
    if (!el) return;
    if (el.paused) {
      setDraft(null);
      if (el.ended || (el.duration && el.currentTime >= el.duration - NEAR)) el.currentTime = 0;
      el.play().catch(() => {});
    } else el.pause();
  };
  const setRate = (r: number) => {
    setRateState(r);
    try {
      localStorage.setItem(RATE_KEY, String(r));
    } catch {
      /* private mode */
    }
  };
  useEffect(() => {
    if (videoRef.current) videoRef.current.playbackRate = rate;
  }, [rate, size]);

  const nextMarker = useCallback(() => markers.find((m) => m.s > t + NEAR), [markers, t]);
  // Back goes to the start of the step playing, or to the step before when already there.
  const prevMarker = useCallback(() => [...markers].reverse().find((m) => m.s < t - 0.6), [markers, t]);
  const goNext = () => {
    const m = nextMarker();
    if (m) seek(m.s);
  };
  const goPrev = () => seek(prevMarker()?.s ?? 0);

  // While playing, follow the time every frame (timeupdate comes four times a second, too
  // coarse for the playhead and for stopping at a step), and stop at each step if asked.
  const stopRef = useRef(stopAtSteps);
  stopRef.current = stopAtSteps;
  useEffect(() => {
    if (!playing) return;
    let raf = 0;
    let last = videoRef.current?.currentTime ?? 0;
    const tick = () => {
      const el = videoRef.current;
      if (!el) return;
      const now = el.currentTime;
      if (stopRef.current && now > last) {
        const hit = markers.find((m) => m.s > last + 0.001 && m.s <= now && m.s > NEAR);
        if (hit) {
          el.pause();
          el.currentTime = hit.s;
          setT(hit.s);
          return;
        }
      }
      last = now;
      setT(now);
      raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [playing, markers]);

  // Opening on a comment: show it from its start, paused.
  const onMeta = (el: HTMLVideoElement) => {
    setSize({ w: el.videoWidth || 16, h: el.videoHeight || 9 });
    el.playbackRate = rate;
    if (isFinite(el.duration)) {
      setDuration(el.duration);
      return ready();
    }
    // Recordings written as they are made (Playwright and browser WebM) carry no duration;
    // seeking far past the end makes the browser find it.
    const found = () => {
      if (!isFinite(el.duration)) return;
      el.removeEventListener("durationchange", found);
      setDuration(el.duration);
      el.currentTime = 0;
      ready();
    };
    el.addEventListener("durationchange", found);
    el.currentTime = 1e101;
  };
  const ready = () => {
    const f = focusPending.current ? threads.find((x) => x.id === focusPending.current) : undefined;
    focusPending.current = undefined;
    if (f) {
      setSelected(f.id);
      setPanel(true);
      if (f.timeRange) seek(sec(f.timeRange.startMs));
    } else if (start) seek(start);
  };

  // The video, fitted into the stage (small recordings are enlarged at most twice).
  const frame = useMemo(() => {
    if (!size || stage.w === 0) return null;
    const s = Math.min((stage.w - 24) / size.w, (stage.h - 24) / size.h, 2);
    const w = Math.max(1, size.w * s);
    const h = Math.max(1, size.h * s);
    return { left: (stage.w - w) / 2, top: (stage.h - h) / 2, w, h };
  }, [size, stage]);

  /** The stretch a new comment covers: as long as the screen around the pin looks as it
   *  does where the person clicked, found on a hidden copy of the video. When the frames
   *  cannot be read, the step marker's stretch instead. */
  const findRange = async (d: Draft): Promise<{ start: number; end: number } | undefined> => {
    finding.current?.abort();
    const ctl = new AbortController();
    finding.current = ctl;
    const total = duration || d.at + MIN_SPAN;
    let start: number;
    let end: number;
    let how: Draft["how"];
    try {
      ({ start, end } = await sceneRange(e.url, d.at, { x: d.x, y: d.y }, 120, ctl.signal));
      how = "scene";
    } catch (err) {
      if (ctl.signal.aborted) return;
      console.warn("Prova: could not compare video frames", err);
      start = [...markers].reverse().find((m) => m.s <= d.at + NEAR)?.s ?? 0;
      end = markers.find((m) => m.s > d.at + NEAR)?.s ?? total;
      how = "marker";
    }
    // A stretch too short to notice while playing is stretched to MIN_SPAN.
    end = Math.min(total, Math.max(end, start + MIN_SPAN));
    setDraft((cur) => (cur && cur.at === d.at && cur.x === d.x && cur.y === d.y && cur.how === "finding" ? { ...cur, start, end, how } : cur));
    return { start, end };
  };

  const onStageClick = (ev: React.MouseEvent) => {
    if ((ev.target as HTMLElement).closest("button, a, .viewer-pop, .pin-draft")) return;
    if (!frame) return;
    const r = stageRef.current!.getBoundingClientRect();
    const x = (ev.clientX - r.left - frame.left) / frame.w;
    const y = (ev.clientY - r.top - frame.top) / frame.h;
    const inside = x >= 0 && x <= 1 && y >= 0 && y <= 1;
    // Like the screenshot viewer: a click while a comment is open closes it; the next opens one.
    // A selected comment whose pin is not on screen has nothing to close.
    const open = mine.some((x) => x.id === selected && inRange(x));
    if (draft || open || !inside) {
      setDraft(null);
      setSelected(undefined);
      finding.current?.abort();
      return;
    }
    setSelected(undefined);
    pause();
    const at = videoRef.current?.currentTime ?? t;
    const d: Draft = { x, y, at, start: at, end: at, how: "finding" };
    setDraft(d);
    found.current = findRange(d);
  };

  const saveDraft = async (body: string) => {
    if (!draft || !e) return;
    // Saved while the stretch is still being looked for: wait for it, or the comment would
    // cover a single frame.
    const { start, end } = (draft.how === "finding" && (await found.current)) || draft;
    const res = await api.addComment({ proofId, evidenceId: e.id, pin: { x: draft.x, y: draft.y }, timeRange: { startMs: ms(start), endMs: ms(Math.max(start, end)) }, body });
    setDraft(null);
    if (res.comment) setSelected(res.comment.id);
    setPanel(true);
    onChange();
  };

  const select = (x: Comment) => {
    setSelected(x.id);
    setDraft(null);
    setPanel(true);
    if (x.timeRange) {
      pause();
      seek(sec(x.timeRange.startMs));
    }
    requestAnimationFrame(() => document.getElementById(`comment-${x.id}`)?.scrollIntoView({ block: "nearest", behavior: "smooth" }));
  };

  // Keyboard, as in common video players: Space or K plays and pauses, arrows move 5 s
  // (Shift: 1 s), comma and period move one frame, J and L go to the previous and next step,
  // < and > change the speed, C turns subtitles on and off, arrows up and down move between videos.
  useEffect(() => {
    const key = (k: KeyboardEvent) => {
      if (typing(k.target) || k.metaKey || k.ctrlKey || k.altKey) return;
      const el = videoRef.current;
      if (!el) return;
      const i = RATES.indexOf(rate);
      switch (k.key) {
        case " ":
        case "k":
        case "K":
          toggle();
          break;
        case "ArrowLeft":
          seek(el.currentTime - (k.shiftKey ? 1 : 5));
          break;
        case "ArrowRight":
          seek(el.currentTime + (k.shiftKey ? 1 : 5));
          break;
        case ",":
          el.pause();
          seek(el.currentTime - FRAME);
          break;
        case ".":
          el.pause();
          seek(el.currentTime + FRAME);
          break;
        case "j":
        case "J":
          goPrev();
          break;
        case "l":
        case "L":
          goNext();
          break;
        case "c":
        case "C":
          if (!captions.length) return;
          setCaptionsOn(!captionsOn);
          break;
        case "<":
          setRate(RATES[Math.max(0, i - 1)]);
          break;
        case ">":
          setRate(RATES[Math.min(RATES.length - 1, i + 1)]);
          break;
        case "ArrowUp":
          if (videos.length > 1) onIndex((index - 1 + videos.length) % videos.length);
          break;
        case "ArrowDown":
          if (videos.length > 1) onIndex((index + 1) % videos.length);
          break;
        default:
          return;
      }
      k.preventDefault();
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  });

  if (!e) return null;
  const synthetic = e.dataSource === DataSource.SYNTHETIC;
  const at = (p: { x: number; y: number }) => (frame ? { left: frame.left + p.x * frame.w, top: frame.top + p.y * frame.h } : { left: 0, top: 0 });
  // A pin shows only during its own stretch, also when its comment is selected.
  const bubbles = visible.filter((x) => x.pin && inRange(x));
  const pct = (s: number) => `${duration ? Math.min(100, Math.max(0, (s / duration) * 100)) : 0}%`;

  return (
    <dialog
      ref={dialog}
      tabIndex={-1}
      className="lightbox viewer video-viewer"
      aria-label={e.title || "Video"}
      onClose={onClose}
      onCancel={(c) => {
        if (draft) {
          c.preventDefault();
          setDraft(null);
        }
      }}
    >
      <div className="lightbox-bar viewer-bar">
        <div className="viewer-title">
          {videos.length > 1 && (
            <div className="shot-nav" role="group" aria-label="Videos">
              <button type="button" onClick={() => onIndex((index - 1 + videos.length) % videos.length)} aria-label="Previous video" title="Previous video (↑)">
                ‹
              </button>
              <span className="muted small nowrap">
                {index + 1} / {videos.length}
              </span>
              <button type="button" onClick={() => onIndex((index + 1) % videos.length)} aria-label="Next video" title="Next video (↓)">
                ›
              </button>
            </div>
          )}
          <span className="lightbox-label">{label(e)}</span>
          <span className="strong" title={e.title}>
            {e.title || "Video"}
          </span>
          <span className={`badge ${synthetic ? "synthetic" : "sensitive"}`}>{sourceLabel[e.dataSource]}</span>
        </div>
        <div className="viewer-actions">
          <button type="button" className={`button small ${panel ? "on" : ""}`} onClick={() => setPanel(!panel)} aria-pressed={panel} title="Show the steps and comments of this video">
            <span className="hide-sm">Steps and comments</span>
            <span className="show-sm">Comments</span>
            <span className="comment-count" aria-label={`${openCount} open`}>
              {openCount}
            </span>
          </button>
        </div>
      </div>
      {marker && (
        <div className="viewer-step" aria-live="polite">
          <span className="pill tiny">
            Step {current + 1} of {markers.length}
          </span>
          {step?.status ? <StatusBadge status={step.status} /> : null}
          <span className="viewer-step-action">{marker.title}</span>
          {step?.expected && (
            <span>
              <span className="muted">Expected</span> {step.expected}
            </span>
          )}
        </div>
      )}
      <div className="viewer-body">
        <div className="video-main">
          <div ref={stageRef} className="viewer-stage video-stage" onClick={onStageClick} tabIndex={-1} aria-label="Video: click to comment on this moment">
            <video
              key={e.id}
              ref={videoRef}
              src={e.url}
              className="video-frame"
              style={frame ? { left: frame.left, top: frame.top, width: frame.w, height: frame.h } : { visibility: "hidden" }}
              preload="auto"
              playsInline
              onLoadedMetadata={(x) => onMeta(x.currentTarget)}
              onDurationChange={(x) => isFinite(x.currentTarget.duration) && setDuration(x.currentTarget.duration)}
              onPlay={() => setPlaying(true)}
              onPause={(x) => (setPlaying(false), setT(x.currentTarget.currentTime))}
              onSeeked={(x) => duration > 0 && setT(x.currentTarget.currentTime)}
              onTimeUpdate={(x) => !playing && duration > 0 && setT(x.currentTarget.currentTime)}
            />
            {frame &&
              bubbles.map((x) => (
                <button
                  key={x.id}
                  type="button"
                  className={`pin video-bubble ${x.resolved ? "resolved" : ""} ${x.id === selected ? "selected" : ""}`}
                  style={at(x.pin!)}
                  onClick={() => select(x)}
                  title={`${rangeLabel(x)}: ${x.body}`}
                  aria-label={`Comment ${x.number}, ${rangeLabel(x)}: ${x.body}`}
                >
                  <span className="video-bubble-n">{x.number}</span>
                  <span className="video-bubble-text">{x.body}</span>
                </button>
              ))}
            {frame && draft && (
              <>
                <span className="pin pin-draft" style={at(draft)} aria-hidden>
                  +
                </span>
                <div className="viewer-pop" style={popAt(at(draft), stage)}>
                  <DraftRange
                    draft={draft}
                    t={t}
                    onStart={(start) => setDraft({ ...draft, start, end: Math.max(draft.end, start), how: "manual" })}
                    onEnd={(end) => setDraft({ ...draft, end, start: Math.min(draft.start, end), how: "manual" })}
                    onAuto={() => {
                      const d: Draft = { ...draft, start: draft.at, end: draft.at, how: "finding" };
                      setDraft(d);
                      found.current = findRange(d);
                    }}
                  />
                  <Composer placeholder="Comment on this spot…" autoFocus onCancel={() => setDraft(null)} submit={saveDraft} />
                </div>
              </>
            )}
          </div>
          {captionsOn && captions.length > 0 && <CaptionStrip captions={captions} current={caption} />}
          <div className="video-controls" role="group" aria-label="Playback">
            <div className="video-buttons">
              <button type="button" className="button small icon-only" onClick={goPrev} title="Previous step (J)" aria-label="Previous step">
                ⏮
              </button>
              <button type="button" className="button small icon-only" onClick={() => (pause(), seek((v()?.currentTime ?? t) - FRAME))} title="Back one frame (,)" aria-label="Back one frame">
                ‹
              </button>
              <button type="button" className="button small primary video-play" onClick={toggle} title="Play or pause (Space)" aria-label={playing ? "Pause" : "Play"}>
                {playing ? "❚❚" : "▶"}
              </button>
              <button type="button" className="button small icon-only" onClick={() => (pause(), seek((v()?.currentTime ?? t) + FRAME))} title="Forward one frame (.)" aria-label="Forward one frame">
                ›
              </button>
              <button type="button" className="button small icon-only" onClick={goNext} disabled={!nextMarker()} title="Next step (L)" aria-label="Next step">
                ⏭
              </button>
              <span className="video-time" aria-label="Time">
                {clock(t)} <span className="muted">/ {clock(duration)}</span>
              </span>
            </div>
            <div className="video-buttons">
              <div className="video-rates" role="group" aria-label="Speed">
                {RATES.map((r) => (
                  <button key={r} type="button" className={r === rate ? "on" : ""} aria-pressed={r === rate} onClick={() => setRate(r)} title="Playback speed (< and >)">
                    {r}×
                  </button>
                ))}
              </div>
              {captions.length > 0 && (
                <label className="check small" title="Show the agent's explanation under the video (C)">
                  <input type="checkbox" checked={captionsOn} onChange={(c) => setCaptionsOn(c.target.checked)} /> Subtitles
                </label>
              )}
              {markers.length > 0 && (
                <label className="check small" title="Pause the video where each step starts">
                  <input type="checkbox" checked={stopAtSteps} onChange={(c) => setStopAtSteps(c.target.checked)} /> Pause at each step
                </label>
              )}
            </div>
          </div>
          {hint && !draft && (
            <p className="video-hint">
              <span>{touch() ? "Tap the video to comment on that moment" : "Click the video to comment on that moment · Space plays and pauses · J / L previous and next step"}</span>
              <button type="button" className="video-hint-close" onClick={closeHint} aria-label="Hide this hint" title="Hide this hint">
                ×
              </button>
            </p>
          )}
          <Timeline
            duration={duration}
            t={t}
            markers={markers}
            captions={captions}
            current={current}
            threads={visible.filter((x) => x.timeRange)}
            selected={selected}
            draft={draft}
            onSeek={seek}
            onSelect={select}
            pct={pct}
          />
        </div>
        {panel && (
          <aside className="viewer-panel" aria-label="Steps and comments of this video">
            <div className="viewer-panel-head">
              <strong>Steps</strong>
              <span className="muted small">{markers.length ? `${markers.length} marked by the agent` : "none marked"}</span>
              <span className="spacer" />
              <button type="button" className="link small" onClick={() => setPanel(false)} aria-label="Hide steps and comments">
                Hide
              </button>
            </div>
            {markers.length === 0 && (
              <p className="muted small">The agent marked no steps in this video. Agents send markers with the video so reviewers can jump between steps.</p>
            )}
            {script.length > 0 && (
              <ol className="marker-list">
                {script.map(({ i, marker: m, caption: c }) =>
                  m ? (
                    <li key={`m${i}`}>
                      <button type="button" className={i === current ? "on" : ""} onClick={() => seek(m.s)} aria-current={i === current ? "step" : undefined}>
                        <span className="marker-time">{clock(m.s)}</span>
                        <span className="marker-title">{m.title}</span>
                        {m.step > 0 && <span className="pill tiny">Step {m.step}</span>}
                      </button>
                    </li>
                  ) : (
                    <li key={`c${i}`}>
                      <button type="button" className={`script-line ${i === caption ? "now" : ""} ${c.kind === CaptionKind.PROBLEM ? "problem" : ""}`} onClick={() => seek(c.s)} title={`Go to ${clock(c.s)}`}>
                        <CaptionText c={c} />
                      </button>
                    </li>
                  ),
                )}
              </ol>
            )}
            <div className="viewer-panel-head">
              <strong>Comments</strong>
              <span className="muted small">on this video</span>
            </div>
            {resolvedCount > 0 && (
              <label className="check small">
                <input type="checkbox" checked={showResolved} onChange={(c) => setShowResolved(c.target.checked)} /> Show {resolvedCount} resolved
              </label>
            )}
            {visible.length === 0 && (
              <p className="muted small">
                {mine.length ? "Every comment here is resolved." : "No comments yet. Pause where something is wrong and click that spot on the video; a comment written below is about the whole video."}
              </p>
            )}
            <div className="thread-list">
              {visible.map((x) => (
                <Thread
                  key={x.id}
                  t={x}
                  onChange={onChange}
                  active={x.id === selected || (inRange(x) && !x.resolved)}
                  onSelect={() => select(x)}
                  image={
                    <button type="button" className="thread-scope link" onClick={() => select(x)}>
                      {rangeLabel(x)}
                    </button>
                  }
                />
              ))}
            </div>
            <Composer placeholder="Comment on the whole video…" submit={(body) => api.addComment({ proofId, evidenceId: e.id, body }).then(onChange)} />
          </aside>
        )}
      </div>
      <div className="viewer-foot">
        <a className="viewer-original" href={e.url} target="_blank" rel="noreferrer">
          Download video ↗
        </a>
        <button type="button" className="button viewer-close" onClick={() => dialog.current?.close()} title="Close (Esc)">
          Close
        </button>
      </div>
    </dialog>
  );
}

function CaptionText({ c }: { c: Caption }) {
  return (
    <span>
      {captionLabel[c.kind] && <b className="caption-kind">{captionLabel[c.kind]}</b>} {c.text}
    </span>
  );
}

/** The agent's explanation of this moment, under the video so it never hides what is being
 *  proven or gets in the way of a pin. Every subtitle is laid out in the same cell, all but
 *  the current one invisible, so the strip is as tall as the longest and the video never
 *  changes size while playing. */
function CaptionStrip({ captions, current }: { captions: Caption[]; current: number }) {
  const now = captions[current];
  return (
    <div className={`video-captions ${now?.kind === CaptionKind.PROBLEM ? "problem" : ""}`}>
      {captions.map((c, i) => (
        <p key={i} className="caption-space" aria-hidden>
          <CaptionText c={c} />
        </p>
      ))}
      <p className="caption-now" aria-live="polite">
        {now && <CaptionText c={now} />}
      </p>
    </div>
  );
}

/** The stretch a new comment covers: found automatically, or set from the playhead. */
function DraftRange({ draft, t, onStart, onEnd, onAuto }: { draft: Draft; t: number; onStart: (s: number) => void; onEnd: (s: number) => void; onAuto: () => void }) {
  const why =
    draft.how === "finding"
      ? "Finding how long this part of the screen stays the same…"
      : draft.how === "scene"
        ? "while this part of the screen stays the same"
        : draft.how === "marker"
          ? "during this step"
          : "as you set it";
  return (
    <div className="draft-range">
      <div>
        <span className="muted small">Shows </span>
        <strong>{draft.how === "finding" ? clock(draft.at) : `${clock(draft.start)} – ${clock(draft.end)}`}</strong>{" "}
        <span className="muted small">{why}</span>
      </div>
      {draft.how !== "finding" && (
        <div className="draft-range-actions" title="Move the playhead on the timeline (or with comma and period) first">
          <button type="button" className="link small" disabled={Math.abs(t - draft.start) < 0.05} onClick={() => onStart(t)}>
            Start at {clock(t)}
          </button>
          <button type="button" className="link small" disabled={Math.abs(t - draft.end) < 0.05} onClick={() => onEnd(t)}>
            End at {clock(t)}
          </button>
          {draft.how === "manual" && (
            <button type="button" className="link small" onClick={onAuto}>
              Find again
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/** The timeline: step markers as segments, comments as bars over the stretch they cover, and
 *  the playhead. Click or drag to move through the video. */
function Timeline({ duration, t, markers, captions, current, threads, selected, draft, onSeek, onSelect, pct }: {
  duration: number;
  t: number;
  markers: Marker[];
  captions: Caption[];
  current: number;
  threads: Comment[];
  selected?: string;
  draft: Draft | null;
  onSeek: (s: number) => void;
  onSelect: (c: Comment) => void;
  pct: (s: number) => string;
}) {
  const track = useRef<HTMLDivElement>(null);
  const [hover, setHover] = useState<number | null>(null);
  const timeAt = (clientX: number) => {
    const r = track.current!.getBoundingClientRect();
    return Math.min(1, Math.max(0, (clientX - r.left) / r.width)) * duration;
  };
  const down = (ev: React.PointerEvent) => {
    if (!duration) return;
    ev.currentTarget.setPointerCapture(ev.pointerId);
    onSeek(timeAt(ev.clientX));
  };
  const move = (ev: React.PointerEvent) => {
    if (!duration) return;
    setHover(timeAt(ev.clientX));
    if (ev.currentTarget.hasPointerCapture(ev.pointerId)) onSeek(timeAt(ev.clientX));
  };
  const hoverMarker = hover === null ? undefined : [...markers].reverse().find((m) => m.s <= hover + NEAR);
  // Comment bars are stacked in lanes so overlapping stretches stay apart.
  const lanes: number[] = [];
  const placed = threads.map((x) => {
    const a = sec(x.timeRange!.startMs);
    const b = Math.max(sec(x.timeRange!.endMs), a);
    let lane = lanes.findIndex((end) => end <= a);
    if (lane < 0) lane = lanes.length;
    lanes[lane] = b + duration * 0.01;
    return { x, a, b, lane };
  });
  return (
    <div className="timeline" style={{ "--lanes": Math.max(1, lanes.length) } as React.CSSProperties}>
      <div className="timeline-comments" aria-label="Comments on the timeline">
        {placed.map(({ x, a, b, lane }) => (
          <button
            key={x.id}
            type="button"
            className={`timeline-comment ${x.resolved ? "resolved" : ""} ${x.id === selected ? "selected" : ""}`}
            style={{ left: pct(a), width: `max(1.4rem, calc(${pct(b)} - ${pct(a)}))`, top: `${lane * 1.5}rem` }}
            onClick={() => onSelect(x)}
            title={`${rangeLabel(x)}: ${x.body}`}
            aria-label={`Comment ${x.number}, ${rangeLabel(x)}`}
          >
            {x.number}
          </button>
        ))}
        {draft && draft.how !== "finding" && <span className="timeline-draft" style={{ left: pct(draft.start), width: `calc(${pct(draft.end)} - ${pct(draft.start)})` }} />}
      </div>
      <div
        ref={track}
        className="timeline-track"
        role="slider"
        tabIndex={0}
        aria-label="Seek"
        aria-valuemin={0}
        aria-valuemax={Math.round(duration)}
        aria-valuenow={Math.round(t)}
        aria-valuetext={clock(t)}
        onPointerDown={down}
        onPointerMove={move}
        onPointerLeave={() => setHover(null)}
      >
        {markers.map((m, i) => {
          const end = markers[i + 1]?.s ?? duration;
          return (
            <span key={i} className={`timeline-step ${i === current ? "on" : ""} ${i % 2 ? "odd" : ""}`} style={{ left: pct(m.s), width: `calc(${pct(end)} - ${pct(m.s)})` }} title={`${clock(m.s)} ${m.title}`}>
              <span className="timeline-step-label">{m.title}</span>
            </span>
          );
        })}
        {captions.map((c, i) =>
          c.kind === CaptionKind.PROBLEM ? (
            <span key={`p${i}`} className="timeline-problem" style={{ left: pct(c.s), width: `calc(${pct(captions[i + 1]?.s ?? duration)} - ${pct(c.s)})` }} title={`${clock(c.s)} Not as expected: ${c.text}`} />
          ) : null,
        )}
        <span className="timeline-played" style={{ width: pct(t) }} />
        <span className="timeline-head" style={{ left: pct(t) }} />
        {hover !== null && (
          <span className="timeline-hover" style={{ left: pct(hover) }}>
            {clock(hover)}
            {hoverMarker ? ` · ${hoverMarker.title}` : ""}
          </span>
        )}
      </div>
    </div>
  );
}

/** Places the comment box beside its pin, inside the stage. */
function popAt(p: { left: number; top: number }, stage: Size): React.CSSProperties {
  const w = Math.min(320, stage.w - 24);
  const h = 230;
  const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));
  if (stage.w - p.left - 30 >= w || p.left - w - 12 >= 12) {
    const left = stage.w - p.left - 30 >= w ? p.left + 18 : p.left - w - 12;
    return { left, top: clamp(p.top - 20, 12, Math.max(12, stage.h - h)), width: w };
  }
  const top = p.top + 12 + h <= stage.h ? p.top + 12 : Math.max(12, p.top - 40 - h);
  return { left: clamp(p.left - w / 2, 12, Math.max(12, stage.w - w - 12)), top, width: w };
}
