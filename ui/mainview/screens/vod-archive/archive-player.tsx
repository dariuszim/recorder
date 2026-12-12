import { useEffect, useRef } from "react"
import { X, Info, Film } from "lucide-react"
import { Button } from "@/components/ui/button"
import {
  RecordingPlayback,
  PlayerActions,
} from "@/components/video-player-dialog"
import { playerStore, playVOD } from "@/lib/play-vod"
import { cn } from "@/lib/utils"
import type { VOD } from "@/lib/daemon"
import { formatDurationSec, playerTitles } from "./format"

export function ArchivePlayer({
  sessions,
  onInfo,
}: {
  sessions: VOD[]
  onInfo: (s: VOD) => void
}) {
  const { dir, file, title, subtitle, open } = playerStore()
  const top = useRef<HTMLElement>(null)
  const session = sessions.find((s) => s.dir === dir)
  useEffect(() => {
    if (open)
      top.current?.scrollIntoView({ block: "start", behavior: "instant" })
  }, [open, dir, file])
  // A deleted part invalidates the combined timeline, even when playback had
  // already advanced to another chapter. Close rather than play a stale plan.
  const parts = session?.files?.map((f) => f.name).join("\n")
  const previous = useRef({ dir, parts })
  useEffect(() => {
    if (
      open &&
      parts !== undefined &&
      previous.current.dir === dir &&
      previous.current.parts !== undefined &&
      parts !== previous.current.parts
    ) {
      playerStore.setState({ open: false })
    }
    previous.current = { dir, parts }
  }, [open, dir, parts])
  if (!open) return null
  return (
    <section
      ref={top}
      aria-label="Recording player"
      className="scroll-mt-4 border-b pb-5"
    >
      <div className="overflow-hidden rounded-xl bg-black">
        <RecordingPlayback key={`${dir}/${file}`} />
      </div>
      <div className="mt-3 flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-lg font-semibold break-words">{title}</h2>
          {subtitle && (
            <p className="mt-1 text-sm text-muted-foreground">{subtitle}</p>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {session && (
            <Button variant="ghost" size="sm" onClick={() => onInfo(session)}>
              <Info className="h-4 w-4" />
              Info & files
            </Button>
          )}
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="Close player"
            title="Close player"
            onClick={() => playerStore.setState({ open: false })}
          >
            <X className="h-4 w-4" />
          </Button>
        </div>
      </div>
      <div className="mt-3 flex flex-wrap items-center justify-between gap-3">
        {session && (session.files?.length ?? 0) > 1 ? (
          <div
            className="flex min-w-0 flex-wrap gap-1.5"
            aria-label="Recording parts"
          >
            {session.files?.map((part, i) => (
              <Button
                key={part.name}
                variant={part.name === file ? "secondary" : "outline"}
                size="sm"
                aria-pressed={part.name === file}
                disabled={part.missing}
                title={part.name}
                className={cn(
                  "tabular-nums",
                  part.name === file && "ring-1 ring-foreground/30",
                )}
                onClick={() =>
                  playVOD(dir, part.name, playerTitles(session, part.name))
                }
              >
                <Film className="h-3.5 w-3.5" />
                Part {i + 1}
                <span className="text-muted-foreground">
                  {formatDurationSec(part.duration_sec)}
                </span>
              </Button>
            ))}
          </div>
        ) : (
          <span />
        )}
        <PlayerActions />
      </div>
    </section>
  )
}
