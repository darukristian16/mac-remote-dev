# 12: Files: change

**What to build:** From the file viewer and row menus, the owner edits and saves text files, creates files and folders, renames, and moves things to the macOS Trash with Undo. Nothing is ever deleted permanently or overwritten (ADR 0003).

**Blocked by:** 11

**Status:** ready-for-agent

- [ ] Edit and Save; new file and new folder via +; rename
- [ ] Create and rename refuse to overwrite an existing path
- [ ] Delete moves to the Trash and Undo restores it
- [ ] API-seam tests on real temporary folders; the Trash move is checked through a fake or a temporary Trash location

Spec: `.scratch/console/SPEC.md`.
