# Feature Specification: Fix or keep a text that is not in the library language

**Issue**: #285 | **Created**: 2026-12-22 | **Status**: Approved (storyboard 24a–24j, 2026-12-22)

## Why

A title or summary marked "Not in French" can be a choice: some people keep an
English title on purpose. The only answers were to replace it or to live with
the warning, and the Library's "Translate N texts…" always asked the AI, even
when TMDB already had the French text for free. #283 removed the false alarms;
this is about the ones that remain.

## User Scenarios

### US1: Keep a text (P1; 24a, 24b, 24c, 24h, 24i)

A title or summary that fails its "in the library language" check gets "Keep
this title" / "Keep this summary" beside "Use it" or "Translate with AI". One
click, no dialog, with an "Undo" notice. The text then shows "Kept by you", and
"Check it again" (Text and Checks tabs) undoes the choice.

### US2: Fix or keep many at once (P1; 24d–24g, 24j)

"Fix N texts…" says how many texts TMDB has (free) and how many need AI (with
the cost); either source can be unticked, and with no AI key only TMDB is
offered. The review shows each text, its source, editable; "Keep the old one"
keeps that item's text; an unticked row stays for later. "Write N texts to
Plex" is the only write. "More" offers "Keep these texts as they are…", and the
Library's "What is missing" filter offers "Text kept by you".

## Requirements

- A kept text's check is n/a: it leaves the score, the counts and "Text not in
  French".
- The choice is for that exact text in that language: a change of the Plex text
  or of the library's language ends it.
- It is stored in Metadatarr only; no request to Plex, and no new kind of write.
- Works at 360 px with 44 px targets.

## Out of scope

Keeping other checks (images, audio, tagline); the iOS app.

## Acceptance

1. Keeping a title removes "Not in French" from the item, the list and the
   overview counts, and raises the score, without a request to Plex.
2. Changing that title in Plex, then scanning, checks it again.
3. With 9 texts on TMDB and 2 without, the batch makes 2 AI requests.
4. Every action works at 360 px with 44 px targets.

API and storage: `docs/SPEC.md` §8.
