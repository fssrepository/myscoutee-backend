# Replacing memory Elements with 28 individual 2K images

## Which file to import

[MEMORY_SINGLE_VIEWS_IMPORT.md](MEMORY_SINGLE_VIEWS_IMPORT.md) defines 28 new Location Elements to replace the seven old grids. This file alone covers the replacement. You can skip the full project import and WORLDS_IMPORT.

If you already imported the first 24 Elements, import only the [four additions for 05](MEMORY_05_SINGLE_VIEWS_IMPORT.md). The 28-Element file includes all four, so importing both files would duplicate them.

## Old grid Elements to remove

Once the new Elements are in place, you can remove the seven four-image Location Elements below from the Elements library. Match each entry by its full old name or canonical key. Keep the new Elements ending in `_01` through `_04`. In older imports, B/C names may end in `Reference Page`, but the canonical keys are the same.

| Old Element name | Old canonical key | Replacement Elements |
| --- | --- | --- |
| MYS MW01_B London Social | `MW01_B` | `MW01_B_01`, `MW01_B_02`, `MW01_B_03`, `MW01_B_04` |
| MYS MW01_C London Social | `MW01_C` | `MW01_C_01`, `MW01_C_02`, `MW01_C_03`, `MW01_C_04` |
| MYS MW02_A Global Routes | `MW02` | `MW02_A_01`, `MW02_A_02`, `MW02_A_03`, `MW02_A_04` |
| MYS MW02_C Global Routes | `MW02_C` | `MW02_C_01`, `MW02_C_02`, `MW02_C_03`, `MW02_C_04` |
| MYS MW06_A Human Countermemories | `MW06` | `MW06_A_01`, `MW06_A_02`, `MW06_A_03`, `MW06_A_04` |
| MYS MW06_B Human Countermemories | `MW06_B` | `MW06_B_01`, `MW06_B_02`, `MW06_B_03`, `MW06_B_04` |
| MYS MW06_C Human Countermemories | `MW06_C` | `MW06_C_01`, `MW06_C_02`, `MW06_C_03`, `MW06_C_04` |

Replace only the Element entries. Keep the downloaded images and generation history. No final user-supplied Element IDs were recorded for the seven old grids. The review did not cover the current contents of the external library.

## Elements to keep

- `MYS MW01_A London Social` is the completed sheet 04, saved as `loc_MYS_mys-mw01-a-london-social_s0_v1`.
- `MW02_B` is sheet 08, which stays in 4K.
- All MW03, MW04, MW05, MWP01 and MWP02 sheets.
- All three T01 restaurant sheets and all three HRW07 clinic sheets.
- All real-world, character, character morph, other morph and typography Elements.

After replacement, the plan calls for 51 memory Elements across 23 retained 4K sheets and 28 individual 2K images. The current count in the interface remains unverified.

## Generation order

Follow the numbering in the prompt library. See the [full sequence and missing inputs](../../../02_library/worlds/memories/SINGLE_VIEWS.md). A `REFERENCE SETUP INCOMPLETE` line at the start of a prompt also flags a missing reference.

- `05_01` is ready and needs no image reference.
- `05_02` is ready with the Element ID of the `05_01` image linked.
- `05_03` is ready with the Element ID of the `05_02` image linked.
- `05_04` is ready with the protagonist reference linked.

After creating each new Element, copy its actual Higgsfield ID into the prompts that use it. Neither the import name nor the canonical key provides a working @handle.
