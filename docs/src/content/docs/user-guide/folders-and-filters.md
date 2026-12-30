---
title: Folders and filters
description: How to find what is wrong on the Checks and Rules screens, narrow the lists and file items in folders.
---

The Checks screen (`#/checks`) and the Rules screen (`#/rules`) work the same way. From top to bottom: the title with its counts, the filter bar, the saved views, the attention strip and the list. Each screen has its own folders.

The title counts all items: checks, down, unknown and paused on Checks; rules, on, firing and muted on Rules.

## Attention strip

The "Needs attention" panel above the list shows the items to look at, wherever they are filed, so a closed folder hides nothing. The items stay in the list too. When there is nothing to show it reads "Nothing needs attention". The filter bar narrows the strip as well.

| Screen | In the strip | Time shown |
|---|---|---|
| Checks | Checks that are down or unknown. Paused checks are not listed | How long the check has been in that state, for example "for 3 h". No time when the start is not known |
| Rules | Rules that are firing, muted or have per-node limits, switched on or off | Firing: how long, from the oldest open or snoozed issue. Muted: "muted until 18:00". Per-node limits: "2 overrides" |

A rule that is in the strip for several reasons shows each of them, separated by "·". Each row also names the folder path, for example "Infrastructure › Remote access", or "Not in a folder".

A rule is firing while it has an open or snoozed issue. Issues of informational rules do not count.

## Filter bar

The search field matches as you type, ignoring case. Escape clears it. The folder path is searched along with:

- Checks: id, node id and name, target, type and item key (`probe/<id>`)
- Rules: name, node glob, item key, node kinds and node tags

| Filter | Checks | Rules |
|---|---|---|
| State chips | Down, Unknown, Up, Paused | Firing, Muted, Off, Has overrides |
| Second set of chips | Map, Config (where the check comes from) | Critical, Warning |
| Pickers | Node, Type, Folder | Watches, Folder |

Chips of one set widen each other: Down and Unknown shows both. The two sets, the pickers and the search all have to match. The Folder picker includes the folders inside the chosen one, and "Not in a folder" lists the unfiled items.

While a filter or search is set, folders with no match are hidden and folders with a match open. The word and count on a folder row still describe everything inside it. When nothing matches, the list says so and offers "Clear filters".

The filters are kept in the address, for example `#/checks?state=down&folder=12`, so you can bookmark or reload a filtered view. Opening an item keeps them.

## Saved views

The row under the filter bar holds views, each with the number of items it matches.

- Three are built in: Needs attention, All, and Paused (Checks) or Muted (Rules)
- "Save this view" stores the current filters and "Tree by" choice under a name of 1 to 40 characters. Saving under an existing name replaces that view
- Remove a saved view with the cross beside it. A screen holds up to 30 saved views

Views are stored on the server for your user, so they are there on your phone too.

## Tree by

"Tree by" chooses how the list is grouped.

| Screen | Choices |
|---|---|
| Checks | Folder (default), Node, Type |
| Rules | Folder (default), Watches, Severity |

Only Folder is a nested tree that you arrange yourself. The other choices are one level, built from the data. "Watches" sorts each rule by its item key into the first family that fits:

| Family | Rules |
|---|---|
| SMART | The key contains `smart_` |
| Checks | The key starts with `probe/` |
| Disks and RAID | The key contains `fs_`, `zfs_`, `raid` or `disk_`, or a word starting `md_` or `ata_` |
| Machines | Availability rules, and keys that contain `memory`, `cpu`, `load`, `systemd`, `kernel`, `apt_`, `ups_` or `temp` |
| Other | Everything else |

## Reading the list

A folder or group row shows the worst state of everything inside and the total count. Only the worst state is named.

| Screen | Words, worst first |
|---|---|
| Checks | "1 down", "1 unknown", "1 paused", "all up" |
| Rules | "1 firing", "1 muted", "1 overridden", "1 off", "all quiet" |

A folder that holds a down or unknown check, or a firing or muted rule, is open when the page loads. Off rules and per-node limits do not open a folder. Which other folders you opened or closed is remembered for your user on each screen. Folders you open or close while a filter is set are not remembered.

Folders are ordered by name. An empty folder reads "empty" in place of the count, and shows the line "Empty folder" when open. "Not in a folder" is always last and cannot be renamed, moved or deleted. With no folders at all the list is flat.

## Folders

An administrator creates folders with "New folder", or with "New folder inside" from a folder's menu. A name is 1 to 80 characters and is unique within its parent, ignoring case. Folders nest at most 6 levels deep. An item is in one folder or none, and a new item does not need one.

The folder menu has Rename, New folder inside, Move and Delete. A folder at level 6 has no New folder inside.

### Deleting a folder

Deleting a folder deletes no check or rule. The dialog says where the contents go before you confirm:

- Its folders and items move to the parent folder
- For a top-level folder, its folders move to the top level and its items to "Not in a folder"
- A folder that has the same name as one already there merges with it, with its items and folders, at every level below

A check is filed by its node and id. A check given another node or id in the config file is no longer in its old folder.

## Moving things

| Way | How |
|---|---|
| Row menu | "Move to folder" on an item, "Move" on a folder. The dialog lists the folders with their counts, and can create a folder inside the one you pick. Folders that cannot take the move are greyed out with the reason |
| Several items | With "Tree by" on Folder, tick the boxes, then "Move to folder" in the bar above the list |
| Drag and drop | With a mouse, drag an item or folder onto a folder, or onto "Not in a folder". A folder dropped on "Not in a folder" moves to the top level. Dragging a ticked item moves every ticked item |
| Editor | The check and rule editors have a Folder field. A new item starts in the folder the list is narrowed to. Checks made from the map have no editor, so move them from the list |

A move or rename shows at once. If the server refuses it, the list goes back and the reason is shown.

## Viewers

Viewers see the folders, the strip and the filters, search, and save their own views. They have no controls to create, rename, move or delete, and no checkboxes.

## On a phone

The chips and pickers sit behind the "Filters" button, which shows how many are set. The saved views scroll sideways. Check rows keep the name and rule rows keep the rule and its switch. There is no drag and drop: use "Move to folder".
