import { useEffect, useRef } from "react";
import { createH264Painter, placeCursor, type H264Painter } from "../lib/remoteVideo";
import { useScreenDesk } from "../lib/screenDesk";

/** The watched screen when chat share uses the remote-control encoder. */
export default function ScreenDeskView({ className }: { className?: string }) {
  const { frame, cursor } = useScreenDesk();
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const cursorRef = useRef<HTMLImageElement>(null);
  const painterRef = useRef<H264Painter | null>(null);
  const pngRef = useRef("");

  useEffect(() => {
    const canvas = canvasRef.current;
    const mark = cursorRef.current;
    if (!canvas || !frame) {
      return;
    }
    if (frame.codec === "jpeg") {
      return;
    }
    if (!painterRef.current || painterRef.current.canvas !== canvas) {
      painterRef.current?.close();
      painterRef.current = createH264Painter(canvas);
    }
    painterRef.current.paint(frame);
    if (!mark || !cursor) {
      return;
    }
    if (cursor.png && cursor.png !== pngRef.current) {
      pngRef.current = cursor.png;
      mark.src = `data:image/png;base64,${cursor.png}`;
    }
    placeCursor(canvas, mark, frame.w, frame.h, cursor);
  }, [cursor, frame]);

  useEffect(() => () => painterRef.current?.close(), []);

  if (!frame || frame.codec === "jpeg") {
    return null;
  }
  return (
    <div className={className ?? "screen-desk"}>
      <canvas ref={canvasRef} />
      <img ref={cursorRef} className="screen-desk-cursor" alt="" draggable={false} />
    </div>
  );
}
