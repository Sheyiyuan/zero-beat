#!/usr/bin/env python3
"""Zero Beat developer workbench entrypoint."""
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))

from zb_bench.cli.main import main

if __name__ == "__main__":
    main()
