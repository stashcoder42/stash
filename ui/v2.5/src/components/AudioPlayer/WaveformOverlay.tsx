import React, { useEffect, useRef, useState } from "react";
import WaveSurfer from "wavesurfer.js";

// Without generated peaks the waveform can only be drawn by fetching and
// decoding the whole file in the browser. That is a second download of the
// audio plus a decode buffer proportional to its length, so it is only done
// for files up to this duration (10 minutes). Longer files, or files whose
// duration is unknown, show no waveform until peaks are generated
// (Tasks > Generate > Audio waveform peaks).
export const CLIENT_DECODE_MAX_SECONDS = 600;

// The peaks JSON served by /audio/{id}/peaks.
interface IPeaksFile {
  duration: number;
  peaks: number[];
}

type WaveformSource =
  | { kind: "pending" }
  | { kind: "peaks"; peaks: number[]; duration: number }
  | { kind: "decode" }
  | { kind: "none" };

function fallbackSource(duration: number | undefined): WaveformSource {
  if (duration && duration > 0 && duration <= CLIENT_DECODE_MAX_SECONDS) {
    return { kind: "decode" };
  }
  return { kind: "none" };
}

async function fetchPeaks(
  url: string,
  signal: AbortSignal
): Promise<IPeaksFile | undefined> {
  const res = await fetch(url, { signal });
  if (!res.ok) return undefined;
  const data = (await res.json()) as Partial<IPeaksFile>;
  if (
    !Array.isArray(data.peaks) ||
    data.peaks.length === 0 ||
    typeof data.duration !== "number" ||
    data.duration <= 0
  ) {
    return undefined;
  }
  return { peaks: data.peaks, duration: data.duration };
}

interface IWaveformOverlayProps {
  // URL of the generated peaks JSON, or null/undefined if not generated
  peaksUrl?: string | null;
  // the file's probed duration in seconds, used to decide on client decode
  duration?: number;
  // the media element video.js owns. WaveSurfer attaches to it rather than
  // creating its own, so there is only ever one player: seeking on the
  // waveform sets currentTime on it, and its playback moves the cursor.
  getMediaElement: () => HTMLMediaElement | undefined;
  height?: number;
}

// Draws a WaveSurfer waveform over the bottom of the audio player. Uses the
// server-generated peaks when present; otherwise falls back to client decode
// for short files and draws nothing for long ones.
//
// The caller re-mounts this (via key) when the audio changes.
export const WaveformOverlay: React.FC<IWaveformOverlayProps> = ({
  peaksUrl,
  duration,
  getMediaElement,
  height = 96,
}) => {
  const containerRef = useRef<HTMLDivElement>(null);
  const [source, setSource] = useState<WaveformSource>(() =>
    peaksUrl ? { kind: "pending" } : fallbackSource(duration)
  );

  // resolve the source: server peaks first, falling back when absent
  useEffect(() => {
    if (!peaksUrl) {
      setSource(fallbackSource(duration));
      return;
    }

    const controller = new AbortController();
    setSource({ kind: "pending" });
    fetchPeaks(peaksUrl, controller.signal)
      .then((data) => {
        if (controller.signal.aborted) return;
        setSource(
          data
            ? { kind: "peaks", peaks: data.peaks, duration: data.duration }
            : fallbackSource(duration)
        );
      })
      .catch(() => {
        if (controller.signal.aborted) return;
        setSource(fallbackSource(duration));
      });

    return () => controller.abort();
  }, [peaksUrl, duration]);

  useEffect(() => {
    if (source.kind !== "peaks" && source.kind !== "decode") return;

    const container = containerRef.current;
    const media = getMediaElement();
    if (!container || !media) return;

    let ws: WaveSurfer | undefined;
    let raisedPreload = false;
    try {
      // No `url` is passed: WaveSurfer then uses the media element's own src,
      // so it never resets the source video.js loaded. With peaks it fetches
      // nothing; in decode mode it fetches that src once and decodes it.
      ws = WaveSurfer.create({
        container,
        media,
        height,
        waveColor: "rgba(255, 255, 255, 0.35)",
        progressColor: "rgba(120, 190, 255, 0.9)",
        cursorColor: "rgba(255, 255, 255, 0.85)",
        cursorWidth: 1,
        barWidth: 2,
        barGap: 1,
        barRadius: 2,
        normalize: true,
        // The player preloads nothing, so the media element has no duration
        // until playback starts and WaveSurfer would wait on loadedmetadata
        // forever. Passing the duration lets it render straight away.
        ...(source.kind === "peaks"
          ? { peaks: [source.peaks], duration: source.duration }
          : { duration }),
      });

      // A seek made before playback has started lands while the element
      // still has no metadata (preload is "none"), so the browser only
      // records it as the start position and video.js keeps showing 0:00.
      // Raising preload to "metadata" on the first such interaction lets
      // the browser read the header, apply the pending seek and fire the
      // events video.js updates its control bar from, without fetching the
      // whole file.
      ws.on("interaction", () => {
        if (
          media.readyState === HTMLMediaElement.HAVE_NOTHING &&
          media.preload === "none"
        ) {
          media.preload = "metadata";
          raisedPreload = true;
        }
      });

      ws.on("error", (err) => {
        // a waveform failure must not take the player down with it
        // eslint-disable-next-line no-console
        console.warn("WaveformOverlay: wavesurfer error", err);
      });
    } catch (err) {
      // eslint-disable-next-line no-console
      console.warn("WaveformOverlay: failed to create wavesurfer", err);
      return;
    }

    return () => {
      // with external media, destroy leaves the element to video.js
      ws?.destroy();
      // the element outlives this overlay; put back the player's "none" so
      // the next audio loaded into it does not preload either
      if (raisedPreload) media.preload = "none";
    };
  }, [source, duration, getMediaElement, height]);

  if (source.kind === "none") return null;

  return (
    <div
      className="waveform-overlay"
      data-waveform-source={source.kind}
      ref={containerRef}
    />
  );
};

export default WaveformOverlay;
