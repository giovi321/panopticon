---
title: Folders
description: Endpoints that list, create, change and delete the folders of the Checks and Rules screens, and file items in them.
---

The [Checks and Rules screens](../../user-guide/folders-and-filters/) file their items in nested folders, one tree per screen. `screen` is `checks` or `rules`. An item ref is a check's `node/id`, or a rule id as text.

## Roles and errors

Viewers may send the `GET` request. Every write needs an admin. An MCP token does not reach these routes (`401`); the read tool `list_folders` is the MCP way in.

Errors answer `{"error": "..."}` in words the screens show.

| Status | When | Error text |
|---|---|---|
| `400` | the screen is neither `checks` nor `rules` | `screen must be checks or rules` |
| `400` | a name is empty or too long | `a folder name is 1 to 80 characters` |
| `400` | the folder would sit below level 6 | `folders nest at most 6 levels deep` |
| `400` | a move into itself or a folder inside it | `a folder cannot move into itself or into a folder inside it` |
| `400` | an item ref or the number of refs is not valid | `item refs: give 1 to 500, each a check node/id or a rule id` |
| `400` | `PUT /api/folders/items` without `folderId` | `folderId is required; null unfiles` |
| `400` | the body or the id in the path cannot be read | says what is wrong |
| `403` | a viewer sent a write | |
| `404` | no such folder | `folder not found` |
| `409` | the parent already has a folder with that name, ignoring case | `a folder with that name is already in this folder` |
| `500` | the call failed | |
| `503` | folders are off on this server | `folders are off` |

## GET /api/folders?screen=checks

The folders of one screen, ordered by name ignoring case, and which folder each item is in.

```json
{
  "folders": [
    { "id": 3, "parentId": null, "name": "Infrastructure", "position": 0 },
    { "id": 4, "parentId": 3, "name": "Remote access", "position": 0 }
  ],
  "items": { "host1/web": 4, "host2/db": 3 }
}
```

`parentId` is `null` at the top level. `items` lists only filed items. It can name an item that no longer exists, which the screens ignore.

## POST /api/folders

Creates a folder. `parentId` is `null` or left out for the top level. The name is trimmed.

```json
{ "screen": "checks", "parentId": 3, "name": "Remote access" }
```

Answers the folder:

```json
{ "id": 4, "parentId": 3, "name": "Remote access", "position": 0 }
```

## PATCH /api/folders/{id}

Renames or moves a folder. Send only what changes. A `parentId` left out keeps the parent; `null` moves the folder to the top level. `position` is stored, but folders are ordered by name.

```json
{ "name": "Access", "parentId": null }
```

Answers the folder as it is after the change. If any part is refused, nothing changes.

## DELETE /api/folders/{id}

Deletes a folder and answers `204`. No item is deleted. Child folders and items move to the parent. Deleting a top-level folder moves its child folders to the top level and unfiles its items. A child folder whose name is already taken in the parent merges into that folder, at every level below.

## PUT /api/folders/items

Files 1 to 500 items in one folder, and answers `204`. `folderId` is required; `null` unfiles them. All refs are placed or none.

```json
{ "screen": "rules", "itemRefs": ["5", "12"], "folderId": 7 }
```

A ref is 1 to 200 characters. A check ref contains `/`; a rule ref is a positive whole number. The server does not check that the item exists. Deleting a rule removes its placement.

## MCP

`list_folders` takes `screen` (`checks` or `rules`) and answers as `GET /api/folders` does. No MCP tool changes folders. See [MCP access](../../admin-guide/mcp-access/).
