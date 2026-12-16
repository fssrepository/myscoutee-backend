# Shortened prompts for P00–P05 based on the finished clips

We rewrote the scenes visible in the downloaded videos as shorter prompts. Across the six files, the total fell from **68,912 to 19,994 characters, a reduction of 71%**. The prompts retain every original reference handle. Whether these shorter descriptions would generate the same footage remains untested.

| Clip | Characters (production → shortened) | Reference Elements |
| --- | ---: | ---: |
| [P00](P00/video.txt) | 5 670 → 906 | 1 |
| [P01](P01/video.txt) | 12 232 → 3 255 | 22 |
| [P02](P02/video.txt) | 12 136 → 3 726 | 27 |
| [P03](P03/video.txt) | 13 543 → 3 944 | 28 |
| [P04](P04/video.txt) | 12 174 → 4 168 | 29 |
| [P05](P05/video.txt) | 13 157 → 3 995 | 27 |

[STATISTICS.md](STATISTICS.md) contains the summary table for publication. The same section appears in the [project brief](../../00_project/project_brief.txt). The experiment left the `draft`, `prerelease` and `production` prompts unchanged. Draft chapters 01–07 use different timings, so the comparison uses the production prompts for clips P00–P05.

## How to read the percentages

- **Shorter text** measures the reduction in character count from the production file to the shortened file, including spaces, line breaks and reference handles.
- **Story match** measures how many listed story events appear on screen. Each recognisable event earns 1 point, a simplified or partly incorrect version earns 0.5 and an unrecognisable event earns 0.
- **Detail loss** equals 100% minus the percentage of separately scored execution details retained. The criteria cover the uninterrupted camera path, material continuity, simultaneous morphs, separation of present and memory, and rating card rules. Loss includes simplifications, omissions and substitutions regardless of intent.
- **Reference match** measures visible resemblance to each Element. A distinctive match earns 1 point, a partial match or one blended with other references earns 0.5 and an unrecognisable match earns 0. These scores cannot tell us how the model used the reference internally. One panel of a four-panel sheet may be recognisable even if the others are absent.

Visual scores are subjective estimates rounded to the nearest 5 percentage points. The selected criteria have equal weight and cover only part of each prompt. Keep the story and detail measures separate. Neither gives a universal score for prompt adherence. We left uncertain details unscored and excluded them from the denominator. A reference may have influenced the result even when it is hard to recognise. Several references can also depict the same scene or character.

## Evidence and limitations

We reviewed the individual downloads `/home/raxim/Downloads/p00.mp4` through `p05.mp4`, excluding stitched or spatially corrected previews. P00 already contained the corrected ident, so the raw generation alone cannot take credit for the correct title. P04 used a more permissive opening-frame rule that was later withdrawn. We assessed P04 under the rule in effect at the time.

We sampled each video at 2 frames per second throughout and at 6 frames per second for selected fast changes. We checked the numbers on the phone in P02 and the end frames at full resolution. The review covered sampled images. We did not score music or sound effects. The brief audio paragraphs in the shortened prompts preserve the original creative intent. We did not verify them against the soundtrack.

We also inspected the images attached to the Elements at the time of scoring, covering 134 references across the clips. An Element used in several clips has one row per clip. The two images attached to R010 count as one Element. Those attachments cannot establish the exact inputs used for earlier generations. The reference assessment records the Element and media versions available at the time of scoring.

- [assessment.csv](assessment.csv) lists 92 story and execution criteria with scores, local times and evidence.
- [reference_assessment.csv](reference_assessment.csv) lists every reference handle by clip, its visible match, the time and the attachment IDs checked.
- [metrics.csv](metrics.csv) contains exact character counts, score totals, denominators and unrounded percentages.
- [source_manifest.json](source_manifest.json) records SHA-256 hashes for the source videos and prompts, along with resolution and duration.

## What changed in the shorter descriptions

P01 keeps the street, statue, café opening and smile. It leaves out the separate empty lunch place and the COFFEE–KÁVÉ morph because the footage did not show them clearly. P02 shows the profile age changing **from 47 to 33**. The requested starting age was 37. The shortened prompt specifies only the visible final age of 33. The assessment records the discrepancy separately.

P03 spends about seven seconds on the street and station, compressing the gate, bus, taxi and hotel into the later part of the clip. P04 shows most of the major memories as separate views. The continuous changes from plants to railway sleepers and between objects are hard to follow in full.

The offices in P05 are recognisable. The three conflicting records, the separate insurance issue and the final handover are hard or impossible to identify. The corridor and degree panels from MWP01_C appear even though the P05 scene description did not call for them. This explains how reference match can exceed story match. A recognisable image may depict a different event from the one requested.

## Testing fewer references separately

The shortened files retain the same handles so the first test can isolate the effect of shortening the text. A second test could keep the shortened wording and omit references scored 0 in `reference_assessment.csv`. This would leave P00 unchanged. For the other clips, the CSV identifies which references to keep. Removing overlapping character and location sheets scored 0.5 would be a separate experiment.

This proposed test has yet to establish any improvement. We removed no Elements and ran no new generations. When regenerating the original story, keep references for missing events unless there is another reason to remove them. P05 illustrates why a more targeted reference may help when a shared sheet introduces unwanted panels.

## Last frame of P05 for P06

The **1920×1080** output is `/home/raxim/Downloads/p05_last_frame.png`. The original `p05.mp4` contains 481 decoded frames. The last has index **480** at **20.000 s** (24 fps). Extraction preserved the original frame size and left the MP4 unchanged. It does not automatically attach the PNG to a Higgsfield Element.

We selected the last frame with this command.

```bash
ffmpeg -i /home/raxim/Downloads/p05.mp4 -vf 'select=eq(n\,480)' -frames:v 1 /home/raxim/Downloads/p05_last_frame.png
```
