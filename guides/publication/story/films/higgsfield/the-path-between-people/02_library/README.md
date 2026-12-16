# Image reference library

- [characters](characters) defines individual character identities.
- [morphs/buildings](morphs/buildings) covers transformations of buildings, façades, openings and spaces.
- [morphs/objects](morphs/objects) covers transformations of vehicles, furniture, props and materials.
- [morphs/characters](morphs/characters) shows continuous transformations between selected characters.
- [worlds/real](worlds/real) contains A–B–C environment sheets for the present-day city.
- [worlds/memories](worlds/memories) contains A–B–C sheets for memories, the T01 restaurant and the final clinic setting.
- [typography](typography) covers legible ratings, street signs, changes to individual letters and the closing title.

The real folder depicts the present-day city, where London still changes in impossible ways. The HRW07 clinic sheets stay in the memories folder because of their role in the script. Use them only in the final block.

The [full prompt map](../00_project/elements/index/FULL_PROJECT_PROMPT_MAP.csv) pairs each current import Element with its exact TXT file. Moving a file between folders neither creates an Element nor requires a new import. See elements/README for the latest category imports.

## Reference sheet formats

| Directory | Layout | Full image resolution |
| --- | --- | --- |
| characters | 1×3 with front, back and face views | 3840×2160 (4K), 1280×2160 per panel |
| morphs/buildings, objects, characters | 2×2 with four distinct material states | 3840×2160 (4K) |
| worlds/real, memories | 2×2 with four detailed environment views | 3840×2160 (4K) |
| typography | TY001 uses 3×3 for short rating samples. TY002–TY007 use 2×2 for signs and details. | 3840×2160 (4K) |

Set the resolution selector to 4K for every full sheet. A 2×2 sheet with no margins or gaps gives each cell 1920×1080 pixels. World sheets show separate views. Morph sheets show four distinct spatial states of a single material transformation. The TY001 typography sheet is the only 3×3 layout, with 1280×720 pixels per cell.

Current-city people carry decimal rating cards tinted by score. Memory, clinical and studio identity exceptions remain as specified in each prompt. Umbrellas are forbidden in every active image prompt.

The user confirmed a price of **4 credits per 4K sheet**. The first round for 164 imported Elements costs 656 credits, or 684 with the seven optional maps. See [BUDGET.md](../00_project/BUDGET.md) for the breakdown and the allowance for retries.
