MACH export for Jira Cloud

mach-jira.csv holds 0 epic(s) and 0 story(ies) from MACH Product Studio. Each epic comes
before its stories. Import it once; MACH does not connect to Jira, so nothing else is sent.

Before you start
- Try it first with a test project or a copy of a few rows.
- If you want the MACH ID and the GitHub issue kept in fields of their own, ask a Jira administrator to create two
  custom fields first: "MACH ID" (a short text field) and "GitHub issue" (a URL field). The administrator's
  import can also create them during the import. Without them, both are still in each description.

Where to import
- Jira administrators: Settings > System > External System Import > CSV (Atlassian: "Import data from a CSV file",
  https://support.atlassian.com/jira-cloud-administration/docs/import-data-from-a-csv-file/).
- Others may be able to use the space's own CSV import ("Import work into an existing space in Jira using CSV").
  It keeps the hierarchy too, but may not offer every field below.

Settings on the first screen
- File encoding: UTF-8. Delimiter: comma. Leave the date format as it is: the file holds no dates.
- Choose the Jira project (space) to import into on the import screen; the file does not name one.

Map the columns
- Work item ID  -> Work item ID (the importer may call it Issue ID). Needed for the hierarchy.
- Work type     -> Work type (Issue Type). Values are Epic and Story; if your project calls them something
                   else, tick "Map field value" and choose yours.
- Summary       -> Summary
- Parent        -> Parent. Holds the epic's Work item ID from this file, so each story lands under its epic.
- Description   -> Description. Written in Jira's wiki markup (headings, lists, tables). Do NOT tick
                   "Map field value" for it, or the formatting may be lost.
- Labels        -> Labels (the column repeats; map each one). Every row has "mach" and its MACH ID.
- MACH ID       -> your "MACH ID" field, or leave it unmapped (it is also a label).
- GitHub issue  -> your "GitHub issue" URL field, or leave it unmapped (it is also in the description).

Cells that start with a character a spreadsheet program could read as a formula begin with a single quote (').
Jira keeps that quote; remove it by hand if one appears in a summary.

Not in this file
- SLICE-001: it is already in Jira as TEAM-12.
- SLICE-002: it is not marked ready yet (choose to include drafts to export it).
- EPIC-001: none of its slices is marked ready yet, or all of them are already in Jira.

After the import: hand the keys back
1. In Jira, search for the imported items, for example:  labels = mach
2. Export the results as CSV (all fields, or at least the key and the labels).
3. Give that file to the product manager, who runs:  jira keys <file>
   MACH then knows each item's Jira key, and its pull requests name it, so Jira's GitHub integration links them.
