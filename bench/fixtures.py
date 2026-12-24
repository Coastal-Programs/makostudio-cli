"""Test photos: each is a simple drawing with its name written under it, so what an agent should call it is known."""
import subprocess

# file name -> (caption, colour). Captions are what a person would see in the photo.
MENU = {"IMG_4411.HEIC": ("Bacon and Eggs", "#8b5a2b"), "IMG_4412.HEIC": ("Club Sandwich", "#2f5d50"),
        "IMG_4413.HEIC": ("Club Sandwich (side view)", "#2f5d51"), "IMG_4414.jpg": ("Grilled Halloumi and Avocado Sourdough", "#44546a"),
        "IMG_4415.jpg": ("Caesar Salad", "#3b7a57"), "IMG_4416.HEIC": ("Iced Coffee", "#6b4a3a")}
SHIRTS = {"sunset-front.png": ("Sunset tee, front", "#c4572e"), "sunset-back.png": ("Sunset tee, back", "#c4572f"),
          "wave-front.png": ("Wave tee, front", "#1f5f99"), "wave-back.png": ("Wave tee, back", "#1f609a")}


def draw(path, caption, colour, small=()):
    svg = path.with_name(path.name + ".svg")
    svg.write_text(f'<svg xmlns="http://www.w3.org/2000/svg" width="768" height="768"><rect width="768" height="768" fill="{colour}"/>'
                   '<circle cx="384" cy="350" r="250" fill="#f4f4f0"/><circle cx="320" cy="320" r="70" fill="#f5b800"/>'
                   '<rect x="380" y="300" width="160" height="90" rx="20" fill="#a8322d"/>'
                   f'<text x="384" y="690" font-family="Helvetica" font-size="34" fill="#fff" text-anchor="middle">{caption}</text>'
                   + "".join(f'<text x="384" y="{718 + 20 * n}" font-family="Helvetica" font-size="17" fill="#fff" text-anchor="middle">{line}</text>'
                             for n, line in enumerate(small)) + "</svg>")
    form = {".heic": "heic", ".jpg": "jpeg", ".png": "png"}[path.suffix.lower()]
    png = path.with_name(path.name + ".tmp.png")
    subprocess.run(["sips", "-s", "format", "png", str(svg), "--out", str(png)], check=True, capture_output=True)
    subprocess.run(["sips", "-s", "format", form, str(png), "--out", str(path)], check=True, capture_output=True)
    svg.unlink()
    png.unlink()


def folder(where, photos):
    where.mkdir(exist_ok=True)
    for name, (caption, colour) in photos.items():
        draw(where / name, caption, colour)
