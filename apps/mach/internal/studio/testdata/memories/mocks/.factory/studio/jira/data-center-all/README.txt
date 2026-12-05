MACH export for Jira Data Center

mach-jira.csv holds 0 epic(s) and 1 story(ies) from MACH Product Studio. Each epic comes
before its stories. Import it once; MACH does not connect to Jira, so nothing else is sent.

Before you start
- Try it first with a test project or a copy of a few rows.
- If you want the MACH ID and the GitHub issue kept in fields of their own, ask a Jira administrator to create two
  custom fields first: "MACH ID" (a short text field) and "GitHub issue" (a URL field). The administrator's
  import can also create them during the import. Without them, both are still in each description.

Where to import
- A Jira administrator: the cog > System > External System Import > CSV (Atlassian: "Importing data from CSV",
  https://confluence.atlassian.com/display/ADMINJIRASERVER/Importing+data+from+CSV).
  Atlassian's article on importing epics with their stories names this import, not the per-project one.

Settings on the first screen
- File encoding: UTF-8. Delimiter: comma. Leave the date format as it is: the file holds no dates.
- Choose the Jira project (space) to import into on the import screen; the file does not name one.

Map the columns
- Issue Id      -> Issue Id
- Issue Type    -> Issue Type. Values are Epic and Story; tick "Map field value" if yours differ.
- Summary       -> Summary
- Epic Name     -> Epic Name (filled on epic rows only)
- Epic Link     -> Epic Link. Holds the epic's Epic Name from this file, which is how Atlassian's article
                   links stories to epics imported in the same file.
- Description   -> Description. Written in Jira's wiki markup (headings, lists, tables). Do NOT tick
                   "Map field value" for it, or the formatting may be lost.
- Labels        -> Labels (the column repeats; map each one). Every row has "mach" and its MACH ID.
- MACH ID       -> your "MACH ID" field, or leave it unmapped (it is also a label).
- GitHub issue  -> your "GitHub issue" URL field, or leave it unmapped (it is also in the description).

Cells that start with a character a spreadsheet program could read as a formula begin with a single quote (').
Jira keeps that quote; remove it by hand if one appears in a summary.

Not in this file
- SLICE-001: it is already in Jira as TEAM-12.
- EPIC-001: it is already in Jira as TEAM-2; its slices below name it in their description.

After the import: hand the keys back
1. In Jira, search for the imported items, for example:  labels = mach
2. Export the results as CSV (all fields, or at least the key and the labels).
3. Give that file to the product manager, who runs:  jira keys <file>
   MACH then knows each item's Jira key, and its pull requests name it, so Jira's GitHub integration links them.
