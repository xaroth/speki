---
name: implicit-types
description: Plain values other YAML parsers read as numbers, dates or null.
metadata:
  sexagesimal: 12:30
  sexagesimal-seconds: 1:20:30
  sexagesimal-float: 1:20.5
  leading-zero: 09:30
  zero-hours: 0:30
  zeros: 00:00
  negative-zero: -0:30
  timestamp-t: 2001-12-14T21:59:43
  timestamp-space: 2001-12-14 21:59:43.10 -5
  timestamp-zone: 2001-12-14t21:59:43.10-05:00
  short-date: 2001-1-2
  leading-dot: .5
  exponent-upper: 1E3
  octal-o: 0o17
  binary: 0b101
  nan: .NaN
  upper-null: NULL
  value-key: =
  12:30: sexagesimal key
  <<: merge key
---
