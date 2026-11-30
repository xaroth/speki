---
name: values
description: >
  Checks values against what a JS YAML parser reads:
  it's <b>bold</b> & "quoted".
license: Apache-2.0
compatibility: "Needs \"git\" and café access"
when_to_use: |
  First line.
  Second line.
user-invocable: true
disable-model-invocation: false
argument-hint: "[issue] [branch]"
arguments: [issue, branch]
metadata:
  zero: 0
  negative: -12
  max: 9007199254740991
  min: -9007199254740991
  quoted-number: "1.0"
  quoted-yes: 'yes'
  quoted-null: "null"
  quoted-tilde: "~"
  quoted-date: "2026-11-30"
  quoted-timestamp: "2001-12-14T21:59:43"
  quoted-sexagesimal: "12:30"
  quoted-float: ".5"
  quoted-octal: "0o17"
  quoted-inf: ".inf"
  "12:30": quoted key
  version-string: 1.2.3
  unicode: héllo wörld
  path: /usr/local/bin
  url: https://example.com/a?b=c#d
  nested:
    list:
      - a
      - 2
      - true
    empty-list: []
    empty-map: {}
---

# Values
