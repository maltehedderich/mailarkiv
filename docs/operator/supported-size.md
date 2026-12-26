# Supported size

MailArkiv is tested with 5,000,000 messages. This page has the measured search times, rebuild time, memory, and index size. Read it to choose a server, or to judge whether your archive will fit on the one you have.

Search supports archives of up to 5,000,000 messages, on a host with 4 cores and 8 GiB of memory. The sizing test on 2026-11-26 ran MailArkiv's own import, processing, indexing, and search on 5,000,000 synthetic messages averaging 7.9 KB, on such a host, with 7.25 GiB of its memory visible to Linux:

| Measure                                      | Result             | Target         |
| -------------------------------------------- | ------------------ | -------------- |
| 95th percentile search, without prefix words | 211 ms             | Under 1 second |
| 95th percentile search, with prefix words    | 461 ms             | Under 1 second |
| Full rebuild                                 | 2 hours 44 minutes | Within 8 hours |
| Peak memory allocated by the search process  | 774 MiB            | Under 1 GiB    |
| Index size                                   | 2.43 GiB           |                |
| Processing and first index build             | 5 hours 59 minutes |                |

Every target held, so 5,000,000 is the supported size. The slowest single search was a 2-character prefix, which matches nearly every message: its 95th percentile was 2.1 seconds. [The sizing results](../research/search-sizing/README.md) have the method and every number.
