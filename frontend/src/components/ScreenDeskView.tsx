import { useEffect, useRef } from "react";
import { createH264Painter, type H264Painter } from "../lib/remoteVideo";
import { useScreenDesk } from "../lib/screenDesk";

/** The watched screen when chat share uses the remote-control encoder. */
export default function ScreenDeskView({ className }: { className?: string }) {
  const { frame, cursor } = useScreenDesk();
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const cursorRef = useRef<HTMLImageElement>(null);
  const painterRef = useRef<H264Painter | null>(null);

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
    mark.style.display = "none";
    canvas.style.cursor = "";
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
