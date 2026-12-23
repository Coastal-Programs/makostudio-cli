# Building a workflow

`mako` has no command that adds one step at a time. Write the whole workflow as one JSON file, save it, then check it with a free price run.

1. Choose models with `mako models`. Use current ones, not legacy.
2. Write `workflow.json`, as below.
3. Save it. This checks only the shape of the file and spends nothing:

   ```bash
   mako workflows import workflow.json --name "Shoe ads"
   ```

4. Check and price it. **Saving is not checking:** a broken workflow saves fine and only fails here. Do this even when the person doesn't want to run it yet.

   ```bash
   mako workflows run <id> --dry-run
   ```

5. If it refuses, fix the file, then replace the steps of the workflow you just made. For one that was already there, ask first.

   ```bash
   mako workflows update <id> --file workflow.json --yes
   ```

You don't need to export other workflows to learn the format.

## The file

One picture and one clip from it, for each of two settings:

```json
{
  "name": "Shoe ads",
  "nodes": [
    {
      "id": "list",
      "type": "iterator",
      "position": { "x": 0, "y": 0 },
      "data": {
        "combine": "zip",
        "binding": "replace",
        "items": [
          { "id": "beach", "text": "A white running shoe on wet sand" },
          { "id": "city", "text": "A white running shoe on a city kerb" }
        ]
      }
    },
    {
      "id": "picture",
      "type": "seedream45",
      "position": { "x": 340, "y": 0 },
      "data": { "aspectRatio": "9:16", "resolution": "2K" }
    },
    {
      "id": "clip",
      "type": "makeVideo",
      "position": { "x": 680, "y": 0 },
      "data": { "model": "<video model id>", "prompt": "Slow push in", "duration": "5", "audioEnabled": false }
    }
  ],
  "edges": [
    { "id": "e1", "source": "list", "sourceHandle": "prompt", "target": "picture", "targetHandle": "prompt" },
    { "id": "e2", "source": "picture", "sourceHandle": "image", "target": "clip", "targetHandle": "firstFrame" }
  ]
}
```

## Steps

| `type` | What it is | `data` | Inputs | Output |
|---|---|---|---|---|
| `iterator` | The list. Steps after it are made once per item | `combine`, `binding`, `items` | `items` | `prompt` |
| `prompt` | Fixed text | `prompt` | | `prompt` |
| `file` | A photo or clip from the library, as below | `fileType` (`image` or `video`), `imageUrl` or `videoUrl` | | `image` or `video` |
| `aiText` | Writes hooks or translations for the list, on their Claude key or ChatGPT plan | `mode`, `count`, `languages`, `prompt` | | `items` |
| `seedream45` | Image, with Seedream 5 Pro (`seedream-5-pro` in `mako models`) | `prompt`, `aspectRatio`, `resolution` | `prompt`, `image1` to `image5` | `image` |
| `nanoBananaPro` | Image, with Nano Banana Pro (`nano-banana-pro`) | the same | the same | `image` |
| `makeVideo` | Video | `model`, `prompt`, `duration`, `resolution`, `aspectRatio`, `audioEnabled` | `prompt`, `firstFrame`, `lastFrame` | `video` |
| `videoVoiceover` | A spoken line over a clip | `script`, `voice` | `video`, `prompt` | `video` |
| `videoSubtitles` | Captions | `style`, `position` | `video` | `video` |
| `videoTrim` | Keep part of a clip | `startTime`, `endTime` | `video` | `video` |
| `videoConcat` | Join clips | `transitions` | `video1` to `video5` | `video` |
| `videoTransition` | Blend two clips | `transitionType`, `duration` | `videoIn`, `videoOut` | `video` |

## Their own photo or clip

A `file` step holds the file's library **address**, which starts with `/api/`. A key such as `image:<id>`, a file name or a web link saves fine, then fails the price run with "A file is unavailable".

| You have | `imageUrl`, or `videoUrl` for a clip |
|---|---|
| A file on their computer | Run `mako assets upload ./photo.png` once (free) and copy the `url` it answers with. A PNG may come back as `.webp`, so don't type it yourself |
| `image:<id>` | `/api/media/images/<id>` |
| `video:<id>` | `/api/media/videos/<id>` |
| `file:/api/files/...` | the same without `file:` |

`mako assets list` without `-o table` shows each item's `url`, ready to copy.

To start the clip from their photo, use this in place of the `picture` step and its two wires above:

```json
{
  "nodes": [
    {
      "id": "photo",
      "type": "file",
      "position": { "x": 340, "y": 200 },
      "data": { "fileType": "image", "imageUrl": "/api/media/images/<id>" }
    }
  ],
  "edges": [
    { "id": "e3", "source": "list", "sourceHandle": "prompt", "target": "clip", "targetHandle": "prompt" },
    { "id": "e4", "source": "photo", "sourceHandle": "image", "target": "clip", "targetHandle": "firstFrame" }
  ]
}
```

To draw new pictures of what is in the photo, wire it to `image1` of an image step instead. For a clip, use `"fileType": "video"`, `videoUrl` and the `video` handle.

## What Studio checks

- `mako` can only run a workflow with **one** `iterator`, so put what changes between versions in it. For one product in several versions, put only the part that differs: three spoken lines go in the list, wired to a `videoVoiceover` step, and the picture and clip are made once.
- A wire names both handles exactly as in the table. An input takes one wire. No loops.
- Step and item IDs use letters, numbers, `-` and `_`, and don't repeat. Up to 24 items.
- With `binding` `replace`, the item becomes the step's whole prompt or script. With `prepend`, it goes before the step's own.
- Every paid step needs a known price. A model whose `price` is null in `mako models` stops the run with "Price unavailable".
- With a `firstFrame`, most models give the clip the picture's shape. Set `aspectRatio` on the image step. A photo keeps its own shape, so tell the person if it isn't the one they asked for.
- The price run doesn't catch a wrong `aspectRatio` on an image step. Take it from `mako models <id> --kind image`.
- `duration` is text, such as `"5"`.
- `videoSwap` steps, and files that carry someone's voice permission, need the person's answer: see `--confirm-media-rights`.
