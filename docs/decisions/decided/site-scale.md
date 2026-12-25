# The local site on a large run

Part of [Decided](../decided.md), an index of [Open decisions](../../decisions.md).

- **#89 The local site draws a bounded part of a run, reads the rest
  when it is asked for, and its conversations are a sample of the
  whole run.** A run of thousands of services must not overload the
  browser, and must not look like its last second only. How it is
  built is in [the local
  site](../../visualization/renderers.md#large-runs).
  - *The page stays one file.* A page from `file://` can load nothing
    (#11), so "progressive" means: the model's head first, then the
    script, then the insides of the conversations, threads and
    processes in inert blocks. The page works while the blocks still
    come in, parses one when a screen needs it, and keeps the last 24.
    Compressed blocks were left out: they can only be read
    asynchronously, and nobody could search the file for a string.
  - *What is not drawn is said, and can be reached.* The mesh groups
    its services from 40 on, draws the 48 busiest boxes and 150 lines,
    and counts the others. Lists hold the rows near the window. The
    filter always searches everything, in slices, and what it finds
    is drawn first.
  - *The newest 100 conversations stay whole.* Of the older ones at
    most 400 are kept: up to 100 that failed, up to 100 that were
    slowest, the rest evenly spread. That is #86's rule, errors and
    slow calls first. Each says why it was taken (`sampled`), and all
    three surfaces show the same 500. A larger number would grow
    `model.json` and the site, which every build writes and none
    removes.
  - *A sampled conversation has no static SVG*, which would be 400
    more files a run.
  - *Motion shows where things went*: boxes glide out of the group
    that opened, a screen gone into grows. It is off when the system
    asks for reduced motion.
