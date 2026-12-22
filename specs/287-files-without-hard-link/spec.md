# Feature Specification: Flag media files that have no hard link

**Issue**: #287 | **Created**: 2026-12-22 | **Status**: Draft, storyboard pending (canvas page 25, boards 25a–25k)

## Why

A file imported from a torrent should be a hard link: the library and the
torrent client then share the same data. When the import copied it instead, it
takes the space twice and nobody notices. Plex gives only a file's path and
size. The maintainer chose to look at the files alone, without connecting to a
torrent client (2026-12-22).

## User Scenarios

### US1: Turn it on (P1; 25a, 25b, 25k)

Settings, Connections has a "Media files" row, "Not set up" by default. It says
what the feature does and gives the Docker Compose lines to add, one per folder
of the Plex libraries. After a restart, "Check again" shows each folder as Found
or Not found. There is no other switch: the folders being there turns it on.

### US2: See the files without a hard link (P1; 25c, 25h)

The Library gets a view "No hard link", with the number of films and episodes and
their total size, largest first.

### US3: Understand one file (P1; 25e, 25g, 25j)

The File box of the item page shows, for each file, its status, size and full
path, what the status means and what can be done.

### US4: Say that no link is needed (P1; 25d, 25f, 25i)

A file whose torrent was removed, or that never came from one, has no hard link
either. "No link needed", for one item or a selection, stops flagging it, with
"Undo" in the notice and "Flag it again" on the page.

## States of a file

| State | When | Tone |
| --- | --- | --- |
| No hard link | the link count is 1 | orange |
| Hard linked | the link count is 2 or more | green |
| No link needed | the count is 1 and the user said so | grey |
| File not found | its library folder is there, the file is not | grey |
| Not checked | its library folder is not in the container, or the file could not be read | grey |

An item with several files is *No hard link* when at least one is ("1 of 2
files"). Otherwise it takes the first of these that one of its files has: File
not found, Not checked, No link needed, Hard linked.

## Requirements

- **FR1 Paths.** The folders are mounted at the same paths as in Plex; there is
  no path mapping. They are the library folders Plex lists (`Location` of
  `/library/sections`). Only paths under one of them are looked at.
- **FR2 Off without the folders.** When none of them is there, nothing is
  checked, and no view, filter, column, status or path is added to any screen
  but Settings.
- **FR3 Read-only.** Only the file's information is read (size, link count),
  never its content. Nothing is created, linked, moved or deleted, and nothing
  is written to Plex. The documented mount is `:ro`.
- **FR4 When.** Every file at the end of a library scan, as links change without
  Plex knowing; the item's files after a webhook rescan; one item on "Check
  again"; all on "Check the files now". One file at a time, in the background.
- **FR5 A missing disk flags nothing.** A file that is not there is "File not
  found", never "No hard link".
- **FR6 No link needed** is kept in Metadatarr for that item and that exact file
  (path and size). A replaced file is checked again. A file that is hard linked
  shows "Hard linked", whatever was said before.
- **FR7 Library.** View "No hard link"; filter "Hard link" with the five states
  and their counts, explained by "What do these mean?"; columns "Hard link" and
  "File size", sortable. The size of an item is that of its files without a hard
  link in this view, and of all its files elsewhere. A line standing for several
  episodes adds them up. The usual selection actions stay under "More".
- **FR8 Copy the paths** copies the full paths of the selection's files without a
  hard link, one per line.
- **FR9 Outside the score.** It is not a check: no entry in `checks.Catalog`, no
  change to the health, the failing checks, "What is missing", the Overview or
  the shared check cases. The iOS app is not concerned.
- **FR10 No false promise.** The texts say that a file with no hard link was
  copied *or* that its torrent is gone. They do not say how much space can be
  recovered.
- **FR11** Works at 360 px with 44 px targets.

## Good to know

- The media folders are enough: the count includes links in folders that
  Metadatarr does not see, so the torrent folders are not mounted.
- The count does not say what the other link is. A file linked to anything else
  counts as hard linked.
- Some network shares always answer 1. Every file is then flagged; the setup
  help says so, and removing the folders turns the feature off.
- The container's user must be able to go through the folders. Otherwise the
  files are "Not checked".

## Deployment

`README.md` documents the optional volumes. In the maintainer's own stack, the
four media folders are added read-only at the paths Plex uses, in a separate
change once this is released.

## Out of scope

Connecting to a torrent client; finding the matching torrent; repairing; path
mapping; the iOS app.

## Acceptance

1. Without the folders, only Settings mentions the feature, and a scan reads no file.
2. A file with a link count of 1 is in "No hard link". Once it is linked, "Check
   again" shows "Hard linked" and it leaves the view.
3. A film with one linked and one unlinked file is in the view as "1 of 2 files".
4. With a disk's folder missing or empty, none of its files is flagged.
5. "No link needed" survives a scan and ends when the file is replaced.
6. No score and no shared check case changes, and Plex receives no write.
7. Every action works at 360 px with 44 px targets.
