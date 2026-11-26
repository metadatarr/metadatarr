#!/usr/bin/env bash
# Probe a Plex Media Server's subtitle API for #105 (see plex-subtitles.md).
#
# Usage:
#   PLEX_URL=http://192.168.1.10:32400 PLEX_TOKEN=xxxx \
#     ./plex-subtitles-probe.sh <ratingKey> [--write] [--keep] [--lang fr]
#
#   <ratingKey>  a movie that has at least one text subtitle (open it in Plex Web:
#                the number after /metadata/ in the URL, or "Get Info" > "View XML").
#   --write      also test uploading (then deleting) a small test subtitle, and, for an
#                embedded subtitle the transcoder won't return as is, select it on the part,
#                retry, then restore the previous selection. Without it, the probe only reads.
#   --keep       with --write: keep the uploaded test subtitle and test that it
#                survives an item refresh (delete it later in Plex, or rerun without --keep).
#   --lang xx    language of the test upload and of the Plex subtitle search (default fr).
#
# Needs bash, curl and jq. The token is sent only in the X-Plex-Token header and is
# never printed. Results go to ./plex-subtitles-probe-<key>-<time>/report.md; read it
# before sharing (it lists file names from the Part keys and subtitle excerpts).
set -euo pipefail

usage() { sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }

KEY="" WRITE=0 KEEP=0 LANG_CODE="fr"
while [ $# -gt 0 ]; do
  case "$1" in
    --write) WRITE=1 ;;
    --keep) KEEP=1 ;;
    --lang) LANG_CODE="${2:?--lang needs a value}"; shift ;;
    -h|--help) usage ;;
    -*) echo "unknown option: $1" >&2; usage ;;
    *) KEY="$1" ;;
  esac
  shift
done
[ -n "$KEY" ] || usage
: "${PLEX_URL:?set PLEX_URL, e.g. http://192.168.1.10:32400}"
: "${PLEX_TOKEN:?set PLEX_TOKEN (Plex Web: Get Info > View XML, X-Plex-Token in the URL)}"
command -v jq >/dev/null || { echo "jq is required" >&2; exit 1; }
PLEX_URL="${PLEX_URL%/}"

OUT="./plex-subtitles-probe-${KEY}-$(date +%Y%m%d-%H%M%S)"
mkdir -p "$OUT"
REPORT="$OUT/report.md"
: >"$REPORT"
say() { printf '%s\n' "$*" | tee -a "$REPORT"; }
H=(-H "X-Plex-Token: ${PLEX_TOKEN}" -H "X-Plex-Client-Identifier: metadatarr-subtitle-probe"
   -H "X-Plex-Product: Metadatarr probe")

# req METHOD PATH OUTFILE [curl args...] -> prints "status content-type"
req() {
  local method="$1" path="$2" out="$3"; shift 3
  curl -sS -X "$method" "${H[@]}" -o "$out" -w '%{http_code} %{content_type}' "$@" "${PLEX_URL}${path}" || echo "000 curl-error"
}
json() { req GET "$1" "$2" -H "Accept: application/json"; }
code() { printf '%s' "${1%% *}"; }
ok() { case "$(code "$1")" in 2??) return 0 ;; *) return 1 ;; esac; }
head_of() { if [ -s "$1" ]; then head -c "${2:-400}" "$1" | tr -d '\r'; echo; else echo "(empty body)"; fi; }

say "# Plex subtitle API probe"
say ""
r=$(json /identity "$OUT/identity.json")
ok "$r" || { say "Cannot reach ${PLEX_URL}/identity (HTTP $(code "$r")). Check PLEX_URL and PLEX_TOKEN."; exit 1; }
say "- Server version: $(jq -r '.MediaContainer.version // "?"' "$OUT/identity.json")"
say "- Item: $KEY, date: $(date -u +%FT%TZ)"

# --- 1. Item, media, parts, streams -------------------------------------------
read_item() { json "/library/metadata/$KEY" "$1"; }
r=$(read_item "$OUT/item.json")
ok "$r" || { say "GET /library/metadata/$KEY failed (HTTP $(code "$r"))"; exit 1; }
META='.MediaContainer.Metadata[0]'
say "- Title: $(jq -r "$META.title" "$OUT/item.json") ($(jq -r "$META.type" "$OUT/item.json"))"
MEDIA_ID=$(jq -r "$META.Media[0].id" "$OUT/item.json")
PART_ID=$(jq -r "$META.Media[0].Part[0].id" "$OUT/item.json")
PART_KEY=$(jq -r "$META.Media[0].Part[0].key" "$OUT/item.json")
PART_SIZE=$(jq -r "$META.Media[0].Part[0].size // 0" "$OUT/item.json")
say "- Media $MEDIA_ID: hasVoiceActivity=$(jq -r "$META.Media[0].hasVoiceActivity // \"(absent)\"" "$OUT/item.json"), part $PART_ID, size $PART_SIZE"
say ""
say "## 1. Streams"
say ""
say '| id | type | codec | lang | key | forced | SDH | canAutoSync | title |'
say '|---|---|---|---|---|---|---|---|---|'
jq -r "$META.Media[].Part[].Stream[] | select(.streamType==2 or .streamType==3) |
  \"| \(.id) | \(if .streamType==2 then \"audio\" else \"subtitle\" end) | \(.codec // \"\") | \(.languageTag // .languageCode // \"\") | \(.key // (if .streamType==3 then \"(none: embedded)\" else \"\" end)) | \(.forced // false) | \(.hearingImpaired // false) | \(.canAutoSync // \"\") | \(.displayTitle // \"\" | gsub(\"\\\\|\";\"/\")) |\"" \
  "$OUT/item.json" | tee -a "$REPORT"
sub_ids() { jq -r "$META.Media[].Part[].Stream[] | select(.streamType==3) | .id" "$1" | sort; }
sub_ids "$OUT/item.json" >"$OUT/subs-before.txt"

# try_transcoder STREAM_ID LABEL: ask Plex's subtitle-only transcoder for the stream as a
# sidecar, with the Generic client profile, then stop the session. Keeps the body only if 2xx.
try_transcoder() {
  local sid="$1" label="$2" sess="metadatarr-probe-$$-$1" path="/video/:/transcode/universal/subtitles" q r
  q="path=%2Flibrary%2Fmetadata%2F$KEY&mediaIndex=0&partIndex=0&subtitleStreamID=$1&subtitles=sidecar"
  q="$q&protocol=http&directPlay=0&directStream=1&session=$sess&X-Plex-Client-Profile-Name=Generic"
  r=$(req GET "$path?$q" "$OUT/stream-$sid.transcode" -H "X-Plex-Session-Identifier: $sess")
  say "- transcoder \`$path\` ($label): HTTP $r, $(wc -c <"$OUT/stream-$sid.transcode") bytes"
  ok "$r" || : >"$OUT/stream-$sid.transcode"
  req GET "/video/:/transcode/universal/stop?session=$sess" /dev/null >/dev/null || true
}

# --- 2. Read subtitle streams ---------------------------------------------------
say ""
say "## 2. Read each subtitle stream as SRT"
say ""
while read -r sid; do
  [ -n "$sid" ] || continue
  codec=$(jq -r "$META.Media[].Part[].Stream[] | select(.id==$sid) | .codec" "$OUT/item.json")
  skey=$(jq -r "$META.Media[].Part[].Stream[] | select(.id==$sid) | .key // \"\"" "$OUT/item.json")
  say "### Stream $sid ($codec, key: ${skey:-none})"
  r=$(req GET "/library/streams/$sid.srt?format=srt&encoding=utf-8" "$OUT/stream-$sid.srt")
  say "- \`GET /library/streams/$sid.srt?format=srt&encoding=utf-8\`: HTTP $r, $(wc -c <"$OUT/stream-$sid.srt") bytes"
  if [ -n "$skey" ]; then
    r=$(req GET "$skey" "$OUT/stream-$sid.raw")
    say "- \`GET $skey\` (its key): HTTP $r, $(wc -c <"$OUT/stream-$sid.raw") bytes"
  fi
  if ! ok "$r" || [ ! -s "$OUT/stream-$sid.srt" ]; then
    try_transcoder "$sid" "as is"
    if [ "$WRITE" -eq 1 ] && [ ! -s "$OUT/stream-$sid.transcode" ]; then
      # The transcoder uses the part's *selected* subtitle: select this one, retry, restore.
      prev=$(jq -r "[$META.Media[0].Part[0].Stream[] | select(.streamType==3 and .selected==true)][0].id // 0" "$OUT/item.json")
      r=$(req PUT "/library/parts/$PART_ID?subtitleStreamID=$sid&allParts=1" /dev/null)
      say "- select stream $sid on the part: HTTP $r"
      try_transcoder "$sid" "after selecting it"
      r=$(req PUT "/library/parts/$PART_ID?subtitleStreamID=$prev&allParts=1" /dev/null)
      say "- restore the previous selection ($prev): HTTP $r"
    fi
    if [ -s "$OUT/stream-$sid.transcode" ]; then
      say '```'
      head_of "$OUT/stream-$sid.transcode" 300 | tee -a "$REPORT"
      say '```'
    fi
  fi
  say '```'
  head_of "$OUT/stream-$sid.srt" 300 | tee -a "$REPORT"
  say '```'
  r=$(req GET "/library/streams/$sid.srt?format=srt&encoding=utf-8&autoAdjustSubtitle=1" "$OUT/stream-$sid.autosync.srt")
  if ok "$r" && [ -s "$OUT/stream-$sid.autosync.srt" ]; then
    if cmp -s "$OUT/stream-$sid.srt" "$OUT/stream-$sid.autosync.srt"; then same="identical to the plain read"; else same="DIFFERENT timings from the plain read"; fi
    say "- with \`autoAdjustSubtitle=1\`: HTTP $(code "$r"), $same"
  else
    say "- with \`autoAdjustSubtitle=1\`: HTTP $r"
  fi
done <"$OUT/subs-before.txt"

# --- 3. Range on the part (release hash without disk access) ------------------
say ""
say "## 3. Byte ranges on the part"
say ""
r=$(req GET "$PART_KEY?download=1" /dev/null -H "Range: bytes=0-65535" -D "$OUT/range-start.headers")
say "- first 64 KB: HTTP $(code "$r"), $(grep -i '^content-range' "$OUT/range-start.headers" | tr -d '\r' || echo 'no Content-Range')"
if [ "$PART_SIZE" -gt 65536 ] 2>/dev/null; then
  r=$(req GET "$PART_KEY?download=1" /dev/null -H "Range: bytes=$((PART_SIZE - 65536))-$((PART_SIZE - 1))" -D "$OUT/range-end.headers")
  say "- last 64 KB: HTTP $(code "$r"), $(grep -i '^content-range' "$OUT/range-end.headers" | tr -d '\r' || echo 'no Content-Range')"
fi

# --- 4. Loudness levels -------------------------------------------------------
say ""
say "## 4. Audio loudness (100 ms samples)"
say ""
AUDIO_ID=$(jq -r "[$META.Media[0].Part[0].Stream[] | select(.streamType==2)][0].id // empty" "$OUT/item.json")
if [ -n "$AUDIO_ID" ]; then
  r=$(json "/library/streams/$AUDIO_ID/levels?subsample=200" "$OUT/levels.json")
  say "- \`GET /library/streams/$AUDIO_ID/levels?subsample=200\`: HTTP $r, $(wc -c <"$OUT/levels.json") bytes"
  say '```'
  head_of "$OUT/levels.json" 300 | tee -a "$REPORT"
  say '```'
else
  say "- no audio stream"
fi

# --- 5. Plex's own subtitle search --------------------------------------------
say ""
say "## 5. Plex subtitle search ($LANG_CODE)"
say ""
r=$(json "/library/metadata/$KEY/subtitles?language=$LANG_CODE&hearingImpaired=0&forced=0" "$OUT/search.json")
say "- HTTP $r, $(jq '[.MediaContainer.Stream // [] | .[]] | length' "$OUT/search.json" 2>/dev/null || echo '?') results"
jq -r '.MediaContainer.Stream // [] | .[:5][] | "  - \(.providerTitle // "?") | score \(.score // "?") | perfectMatch \(.perfectMatch // "?") | \(.displayTitle // .title // "")"' \
  "$OUT/search.json" 2>/dev/null | tee -a "$REPORT" || true

# --- 6. Upload, read back, delete (only with --write) -------------------------
say ""
say "## 6. Upload"
say ""
if [ "$WRITE" -ne 1 ]; then
  say "- skipped (run with --write to test uploading)"
else
  TEST="$OUT/metadatarr-probe.$LANG_CODE.srt"
  printf '1\r\n00:00:01,000 --> 00:00:03,000\r\nMetadatarr probe: line one\r\n\r\n2\r\n00:00:04,000 --> 00:00:06,500\r\nÉté, déjà, garçon (UTF-8 check)\r\n\r\n3\r\n00:00:08,000 --> 00:00:10,000\r\nMetadatarr probe: last line\r\n\r\n' >"$TEST"
  up() { req POST "/library/metadata/$KEY/subtitles?$1" "$OUT/upload-$2.body" -H "Accept: text/plain, */*" -H "Content-Type: text/plain; charset=utf-8" --data-binary "@$TEST"; }
  q="title=Metadatarr%20probe&language=$LANG_CODE&format=srt&forced=0&hearingImpaired=0&mediaItemID=$MEDIA_ID"
  r=$(up "$q" full)
  say "- A, all parameters (\`title, language, format, forced, hearingImpaired, mediaItemID\`): HTTP $r"
  if ! ok "$r"; then
    r=$(up "title=metadatarr-probe.$LANG_CODE.srt&format=srt" plexapi)
    say "- B, python-plexapi style (\`title=<file name>, format\`): HTTP $r"
  fi
  sleep 3
  read_item "$OUT/item-after.json" >/dev/null
  sub_ids "$OUT/item-after.json" >"$OUT/subs-after.txt"
  NEW=$(comm -13 "$OUT/subs-before.txt" "$OUT/subs-after.txt" | head -1)
  if [ -z "$NEW" ]; then
    say "- no new subtitle stream on the item after the upload"
  else
    say "- new stream: $NEW"
    say '```json'
    jq "$META.Media[].Part[].Stream[] | select(.id==$NEW)" "$OUT/item-after.json" | tee -a "$REPORT"
    say '```'
    r=$(req GET "/library/streams/$NEW.srt?format=srt&encoding=utf-8" "$OUT/readback.srt")
    if tr -d '\r' <"$OUT/readback.srt" | grep -q "Été, déjà, garçon"; then rb="text and accents intact"; else rb="text differs, see readback.srt"; fi
    say "- read back: HTTP $(code "$r"), $rb"
    NKEY=$(jq -r "$META.Media[].Part[].Stream[] | select(.id==$NEW) | .key // \"/library/streams/$NEW\"" "$OUT/item-after.json")
    if [ "$KEEP" -eq 1 ]; then
      r=$(req PUT "/library/metadata/$KEY/refresh" /dev/null)
      say "- item refresh: HTTP $r; waiting 60 s"
      sleep 60
      read_item "$OUT/item-refreshed.json" >/dev/null
      if sub_ids "$OUT/item-refreshed.json" | grep -qx "$NEW"; then say "- after refresh: the uploaded stream is still there"; else say "- after refresh: the uploaded stream is GONE (or got a new id)"; fi
      say "- kept: delete \"Metadatarr probe\" later (Plex Web, or DELETE $NKEY)"
    else
      r=$(req DELETE "$NKEY" "$OUT/delete.body")
      say "- \`DELETE $NKEY\`: HTTP $r"
      sleep 2
      read_item "$OUT/item-deleted.json" >/dev/null
      if sub_ids "$OUT/item-deleted.json" | grep -qx "$NEW"; then say "- after delete: the stream is STILL there (check Settings > Library > Allow media deletion)"; else say "- after delete: the stream is gone"; fi
    fi
  fi
fi

say ""
say "Done. Raw responses are in $OUT."
echo
echo "Report: $REPORT"
