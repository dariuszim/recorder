# Recording editor — next stage

Status: design only, no editing API or editor UI is implemented yet.

## User flow

From the VOD archive choose “Edit recording”. The existing player and one
continuous timeline show all recording parts, with existing storyboard previews.
Mark an unwanted interval using start/end buttons at the playhead or editable
HH:MM:SS.mmm fields. Add several intervals, adjust/remove them, then choose
“Preview cuts” to play only the retained intervals. Show the resulting duration
and required free space before export.

“Export edited copy” creates a separate recording next to the original. The
original remains intact. The UI shows queued/running/progress/failure states,
allows cancellation and opens the edited copy after completion. Export must
continue if the browser disconnects and must never publish or upload files.

## Data and API

Use recording IDs resolved by the daemon's index, not arbitrary client paths.
Store an edit decision list with source recording ID, revision/fingerprint of
each source file, ordered removed intervals in integer milliseconds, export
mode and job state. Require a finished, non-deleting, non-moving recording.
Reject NaN, negative or inverted times, times outside the source duration,
overlapping intervals and a result with no retained content. Coalesce adjacent
intervals. Validate against the same source fingerprint again before export.

Add authenticated NATS commands `vod.edits.validate`, `vod.edits.preview`,
`vod.edits.export`, `vod.edits.status` and `vod.edits.cancel`; allowlist only
these subjects in the web bridge. They remain local commands. Avoid arbitrary
FFmpeg arguments, output paths or shell commands supplied by the browser.

## Processing

Extend the existing encoding queue and locking mechanism. Start with one
export worker. Convert global timeline intervals to per-file ranges, trim the
retained pieces with embedded FFmpeg and concatenate to a temporary output on
the target filesystem. Check free space and reserve room for output and
scratch data. On success probe duration/codecs, atomically rename, register a
new recording and regenerate metadata, thumbnails, storyboard and chapter
tracks. Do not copy stale byte offsets or old checksums. On failure/cancel,
remove only the job's temporary files; keep the source untouched. Persist jobs
so interrupted exports can restart safely after a container restart.

Offer “Accurate cuts” (H.264/AAC re-encode, frame-aligned) as default and
“Fast copy” (stream copy, explicitly shown approximate keyframe cuts) only for
compatible source files. Mixed codecs/resolutions require normalization.
Do not describe stream copy as frame-accurate. Store original intervals and
parent recording ID with the result, so the edits remain understandable.

## Acceptance checks

Use generated local test clips with visible frame counters and audio markers.
Cover cuts at start/end, several cuts, cuts spanning file boundaries, mixed
frame rates, missing/replaced source files, unsupported codecs, insufficient
space, cancellation, daemon restart and simultaneous retention/move/delete.
Verify actual output frames/duration, archive indexing, seeking, preview tracks
and that source hashes remain unchanged. No external service participates.
