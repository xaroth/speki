---
name: bad-values
description: Every value type that is refused, one per line.
metadata:
  empty:
  null-word: null
  tilde: ~
  float: 1.5
  exponent: 1e3
  infinity: .inf
  date: 2026-11-30
  tagged: !!str 3
  hex: 0x1F
  octal: 017
  underscore: 1_000
  plus: +5
  big: 9007199254740992
  hidden: "zero\u200bwidth"
  newline: "two\nlines"
  1: integer key
  on: boolean key
  nested:
    dup: a
    dup: b
---
