#!/usr/bin/env python3
"""A ticket a person parked (0.37.0): the one reader every station uses, so they all agree on what "parked" means.

A person parks a ticket to say "not now". It is their decision, recorded in the ticket's cell.json:

    "parked": {"by": "Dana Smith", "at": "<iso>", "why": "<their words>", "via": "terminal" | "floor",
               "stage": "<the stage it was at>", "needs": "<what it waited for, or null>"}

and, once it is unparked, moved to the end of "parkings" with how it came back:

    "parkings": [{"by", "at", "why", "via", "stage", "needs",
                  "unparked": {"by", "at", "via", "how": "named" | "decide" | "command"}}]

A parked ticket is never picked by the Factory's own choice (pull, the supervisor, `product dispatch --ready`), gets no fresh
rounds from a person's start of the line, takes no place under factory.max_parallel or factory.max_parallel_high, and keeps its
branch, working copy, records and rounds exactly as they are. Only a person unparks it: by naming it (`/mach <ticket>`), by
choosing Unpark in `/mach decide`, or with `/mach unpark <ticket>`.

This module only reads. cell.py's `park` and `unpark` commands write the record (a person's decision, refused inside an
execution). Loaded by path, never copied. Standard library only.
"""

import json
from pathlib import Path
from typing import Any, Dict, Optional

KEY = "parked"
HISTORY = "parkings"
WHY_LIMIT = 2000


def of(cell: Any) -> Optional[Dict[str, Any]]:
    """The parking record in a cell's data, or None when the ticket is not parked."""
    found = cell.get(KEY) if isinstance(cell, dict) else None
    return found if isinstance(found, dict) and found.get("at") else None


def read(cellroot: Path) -> Optional[Dict[str, Any]]:
    """The parking record of the ticket whose folder this is, or None. A folder or file that cannot be read is not parked."""
    try:
        return of(json.loads((Path(cellroot) / "cell.json").read_text(encoding="utf-8")))
    except (OSError, UnicodeError, ValueError):
        return None


def is_parked(cellroot: Path) -> bool:
    return read(cellroot) is not None


def words(record: Optional[Dict[str, Any]]) -> Optional[str]:
    """One sentence a person reads: who parked it, when and why. None when not parked."""
    if not record:
        return None
    by = " ".join(str(record.get("by") or "A person").split())[:80]
    when = str(record.get("at") or "")[:10]
    why = " ".join(str(record.get("why") or "").split())[:300]
    return f"Parked by {by}" + (f" on {when}" if when else "") + (f": {why}" if why else ".")
