<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/app-icon/monogram/png/icon-dark-1024.png">
  <img src="assets/app-icon/monogram/png/icon-light-1024.png" alt="Ramus app icon" width="128" height="128">
</picture>

# Ramus

A fast git client for macOS, Windows and Linux that stays light on large
repositories and runs your own git.

[Download](https://github.com/PythonShe/ramus/releases/latest) ·
[Benchmarks](docs/benchmarks.md) ·
[Contributing](CONTRIBUTING.md)

<img src="assets/cards/bento.jpg" alt="Ramus showing the Linux kernel's history, beside three figures: 765 ms to lay out its 1.5 million commits, 171 ms from cold start to the first frame, 60 MiB with ten repositories open and idle" width="800">

</div>

## What it does

- **History**: the commit graph of the whole repository, with filters,
  a file's or a line's history, and blame. Each commit's files show the
  lines they add and delete; its people, co-authors among them, show the
  history of their commits, and it names its children and the branches
  and tags that contain it. Compare two commits, or one with the files
  on disk.
- **Changes**: the lines each change adds and deletes, staged and not,
  a new folder's files listed under it; stage, unstage or discard a
  file, a change or single lines, and commit with co-authors. Dependency
  folders git does not track, as node_modules or .venv, stay out of the
  list and out of staging unless the settings ask for them.
- **Pictures**: a changed PNG, JPEG, GIF, WebP, BMP, TIFF, ICO or SVG
  shows before and after, side by side, swiped, faded one over the other
  or as the difference of their pixels; an SVG shows as its text or as
  the picture.
- **Edit history**: reorder, reword, squash, fix up or drop commits by
  dragging them.
- **Conflicts**: a merge editor that takes a side or both, previews the
  result, and continues, skips or aborts the merge, rebase or cherry-pick.
- **Branches, tags and remotes**: fetch, pull and push, from a button
  beside the branch that shows how far ahead or behind it is; rebase a
  branch onto another, and clean up branches that are gone.
- **Pull requests**: each branch's pull or merge request and the one each
  commit came in by, from GitHub through `gh` or GitLab through `glab`,
  including GitHub stacks, and on GitHub the pictures of commit authors. Review a pull or merge request in the app: its
  files diffed locally, with the lines each changes and the threads under
  their lines; reply, resolve,
  comment on lines, and approve or request changes. Its page says whether
  it can be merged, names its labels and reviewers, lists the checks of
  its latest commit, and shows its conversation as its Markdown reads,
  with what happened to it in between (on GitHub).
- **Worktrees**: every worktree's branch, changes, and how far ahead or
  behind it is.
- **Git LFS**: see who holds a lock, lock a file before editing it, and
  release or force off a lock, through your `git-lfs`; pictures stored in
  LFS diff as pictures.
- **When git refuses**: a write that fails says why, and offers the way
  on: pull before pushing, stash and try again, remove a lock a crashed
  git left behind, or set the name and email git commits with.
- **Snapshots**: uncommitted work is kept before anything that would drop
  it, and can be restored or taken by hand at any time.
- **Statistics**: commits by person, a calendar, heat map and treemaps.
- **Diff and merge tool**: Ramus can be git's `difftool` and `mergetool`.
- **Languages**: English, Simplified and Traditional Chinese, Japanese and
  Korean, following the system's language or chosen in the settings.

## Fast on large repositories

On Apple silicon (p50 of 5 runs, on a machine in use):

| | |
|---|---|
| Linux kernel, open to the first screen of history | 360 ms |
| Linux kernel, all 1,507,472 commits laid out in the graph | 765 ms, 176 MiB |
| Flinging down the kernel's graph, slowest frame of 3,000 | 6.5 ms |
| A commit landing on the kernel's history, to it shown | 151 ms |
| 390,000-file repository, open to a populated status panel | 1.63 s |
| One file saved, to the status showing it (20,000 files) | 162 ms |
| 50 MB text diff, read and shown | 294 ms |
| Ten repositories open and idle | 0.2% CPU, 60 MiB |
| Cold start to first frame (median of 10) | 171 ms |

Ramus reads git's files on disk itself and draws its interface natively on
the GPU, with no web view. Everything that writes runs your `git`, so hooks,
commit signing and credentials behave as they do in the terminal. How the
numbers were taken: [docs/benchmarks.md](docs/benchmarks.md).

## Install

Ramus needs git 2.36 or later. Pull requests need
[`gh`](https://cli.github.com) or [`glab`](https://gitlab.com/gitlab-org/cli),
logged in. Git LFS locks need
[`git-lfs`](https://git-lfs.com).

**macOS** (signed and notarized), 13 or later:

```sh
curl -fsSL https://github.com/PythonShe/ramus/releases/latest/download/install.sh | sh
```

or the `.dmg` from the [latest release](https://github.com/PythonShe/ramus/releases/latest).

**Windows** 10 or later: the setup `.exe` from the
[latest release](https://github.com/PythonShe/ramus/releases/latest), or in
PowerShell:

```powershell
irm https://github.com/PythonShe/ramus/releases/latest/download/install.ps1 | iex
```

The Windows build is not signed yet, so SmartScreen asks before it runs.

**Linux**, with GTK 4.14 or later: the `.deb`, `.rpm` or AppImage from the
[latest release](https://github.com/PythonShe/ramus/releases/latest), or,
for your user alone, without root:

```sh
curl -fsSL https://github.com/PythonShe/ramus/releases/latest/download/install.sh | sh
```

Installs from the install scripts, the `.dmg`, the Windows setup and the
AppImage update themselves: **Check for Updates** is in Settings, under About.
A `.deb` or `.rpm` updates with a newer package.

## From the command line

```sh
ramus .              # open the repository here
ramus log <file>     # a file's history
ramus blame <file>   # who changed each line
ramus diff <a> <b>   # compare two files
```

On Linux the `.deb`, the `.rpm` and the install script put `ramus` on the
path (the install script in `~/.local/bin`), and an AppImage takes the same
arguments. On macOS the command is
`/Applications/Ramus.app/Contents/MacOS/Ramus`, and on Windows
`%LOCALAPPDATA%\Programs\Ramus\Ramus.exe`; link or alias it as `ramus`.

**Settings > Tools > Use Ramus as git's diff and merge tool** sets Ramus
up as both in your git config.

## License

[Apache 2.0](LICENSE). The file icons are from
[Symbols](https://github.com/miguelsolorio/vscode-symbols) by Miguel
Solorio, under the [MIT license](internal/ui/fileicon/LICENSE).
