# Morph library

- [buildings](buildings/README.md) contains 37 building, façade and spatial morphs.
- [objects](objects/README.md) contains 32 object, vehicle and material morphs.
- [characters](characters/README.md) contains 6 morphs between the faces, bodies and clothing of existing characters.

Each 4K 2×2 sheet shows the original form, two clearly distinct intermediate reconstructions and the final form. Preserve fine detail and material continuity even during fast camera moves. A slow, close arc lasting about one second can highlight a single transformation. The original form should be recognisable on approach and the final form as the camera moves on. Check the finished video to see how much detail stays sharp.

Building and object morphs use standalone text prompts. Character morphs take their starting and ending identities from the selected character images. Show the four states as a continuous change without cuts or slides.

The latest [full imports by category](../../00_project/elements/README.md) cover Characters, Worlds and Morphs. Do not import the old file of 105 Elements or its 45-Element supplement alongside them. The [prompt map](../../00_project/elements/index/FULL_PROJECT_PROMPT_MAP.csv) lists the new file locations and category files.

Each of the 75 morph prompts specifies four distinct physical states. Stone, wood, metal, glass, ceramic, fabric, plant fibre and human tissue retain their different material behaviour. Generated images still require visual review.
