"""Prepare the three background worker builds in the temporary checkout."""
from pathlib import Path
import sys
phase,src,dst=sys.argv[1:]
s=Path(src).read_text()
line='\t\t\tdb.CreateMessage(internalMsg)\n'
guard='''\t\t\tif err := db.CreateMessage(internalMsg); err != nil {
\t\t\t\tlog.Error().Err(err).Msg("plugin message persistence failed")
\t\t\t\tcontinue
\t\t\t}
'''
skip='''\t\t\tif internalMsg.Message == "resume" {
\t\t\t\tcontinue
\t\t\t}
'''
if s.count(line)!=1:raise SystemExit('upstream mismatch')
Path(dst).write_text(s.replace(line,{'original':line,'guard':guard,'skip':skip+guard}[phase]))
