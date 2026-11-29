---
name: values
description: 'Checks values against what a JS YAML parser reads: it''s <b>bold</b> & "quoted".'
license: Apache-2.0
compatibility: "Needs \"git\" and café access"
when_to_use: plain text # a comment, not part of the value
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
  quoted-date: "2026-11-30"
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
