# Test data

`labelled-belt-loop.txt`, `train-stop.txt`, `combinator.txt` and
`single-entity.txt` are blueprint strings exported from the game, taken from
the tests of [factorio-blueprint](https://github.com/demipixel/factorio-blueprint)
(MIT License, Copyright (c) 2017 Lucas Simon).

`book.txt` puts those blueprints into a blueprint book (with a book inside and
a deconstruction planner), encoded the way the game does it (version byte
`0`, base64 of zlib). `factorio-2.json` is the first of them as Factorio 2.0
writes a blueprint with "Export to JSON" (version 2.0.28).
