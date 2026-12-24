# Products: add them from photos, picture them, save prompts

## Add products from their photos

Got a link to the product's web page instead? Use `mako products preview <link>`, then `import`: see [library.md](library.md#products).

1. Run `mako products list` before adding anything. Skip what is already there, and say that you skipped it.
2. Look at every photo. One item is one product: its front, back and side shots go in one command. If you can't tell what something is, or whether two photos show the same item, ask first.
   - iPhone `.HEIC` photos upload as they are, so always give mako the original. If you can't open one to look at it, make a copy in a temporary folder, not beside their photos, such as `sips -s format jpeg IMG_1.HEIC --out /tmp/IMG_1.jpg` on a Mac.
3. Add each item with its own command. `create` uploads the files itself, so don't upload them first.

   ```bash
   mako products create --name "Club Sandwich" --photo ./menu/IMG_4412.HEIC --photo ./menu/IMG_4413.HEIC
   ```

   A name is 30 characters at most. Shorten a longer one before you run it: the photos upload before the name is checked.
4. List the names you used, so they can correct any. `mako products update <id> --name "..."` renames one, and `--add-photo` adds a photo to one that exists.

Creating a product is free and needs no price or rights question. If one stops with exit 13, or a batch is cut short, run `mako products list` and add only what is missing. Never add the whole folder again.

## Pictures of their products

`--product <id>` sends that product's photos to the model with your words. Use one `--product` for each picture, unless they want several items together. For several products or backgrounds, price one, multiply, and tell them the total.

Write the prompt to keep the real thing and change what is around it:

```bash
mako image --model <model> --product <id> --dry-run --prompt "Using the attached photo of the club sandwich, keep the food and plate exactly as shown. Put it on a rustic wooden table with soft window light from the left, seen from 45 degrees."
```

Look at each result, and say so if the product itself changed.

## Write prompts

Write them yourself, which is free. `mako prompts improve` spends their ChatGPT plan or Claude key.

- Write full sentences, like a brief to a photographer: subject, place, camera angle, light and mood.
- With a photo attached, say what must stay the same, and describe only what is new. Don't describe their product from imagination: toppings, garnishes or claims you add are shown as if real.
- For words in the picture, such as a menu board or a shop sign, copy each one exactly, in quotes, and say the font and where it sits. Models can misspell, so check the result.
- When trying again, change one thing at a time.

## Save prompts

```bash
mako prompts create --title "Iced Coffee - cafe counter" --image <photo> --prompt - <<'EOF_PROMPT'
Using the attached photo of the iced coffee, keep the glass and drink exactly as shown. Stand it on a bright cafe counter in soft morning light.
EOF_PROMPT
```

- A saved prompt needs a title (100 characters at most), the text (2500) and an example image. For a product, use one of the photo addresses from `mako products get <id>` as it is.
- Saved prompts aren't linked to a product, so put the product's name in the title.
- The text can't be edited later, only the title (`mako prompts rename`). If they want to read it first, show it before saving.
- To use one: `mako prompts list`, then give its text to `mako image --product <id>`.
