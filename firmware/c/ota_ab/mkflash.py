#!/usr/bin/env python3
"""Build a flash image with a real-format picobin PARTITION_TABLE and slot A.

Layout used by the OTA A/B demo:
  sector 0      : PARTITION_TABLE block (singleton, two partitions)
  sectors 1..32 : slot A (non-TBYB updater, 128 KiB)
  sectors 33..64: slot B (empty, TBYB v2 images are written at runtime)
"""
import struct
import sys

MARKER_START = 0xFFFFDED3
MARKER_END = 0xAB123579
ITEM_PARTITION_TABLE = 0x0A
ITEM_LAST = 0x7F

HAS_ID = 1 << 0
LINK_TYPE_A = 1 << 1
HAS_NAME = 1 << 12

PERMS_RW = 0x3F
UNPARTITIONED = 0xFC008000  # all permissions + absolute UF2 family

A_FIRST, A_LAST = 1, 32
B_FIRST, B_LAST = 33, 64


def name_words(name):
    raw = bytearray(((1 + len(name) + 3) // 4) * 4)
    raw[0] = len(name)
    raw[1 : 1 + len(name)] = name.encode()
    return list(struct.unpack("<%dI" % (len(raw) // 4), raw))


def partition_table_block():
    entries = [
        (A_FIRST, A_LAST, HAS_ID | HAS_NAME, 1, "slot-a"),
        (B_FIRST, B_LAST, HAS_ID | HAS_NAME | LINK_TYPE_A, 2, "slot-b"),
    ]
    data = []
    for first, last, flags, pid, name in entries:
        loc = (PERMS_RW << 26) | (first & 0x1FFF) | ((last & 0x1FFF) << 13)
        fl = (PERMS_RW << 26) | flags
        data += [loc, fl, pid & 0xFFFFFFFF, pid >> 32]
        data += name_words(name)
    item_words = [0x0A | ((2 + len(data)) << 8) | (len(entries) << 24), UNPARTITIONED]
    item_words += data
    block = [MARKER_START]
    block += item_words
    block += [0xFF | (len(item_words) << 8), 0, MARKER_END]
    return struct.pack("<%dI" % len(block), *block)


def main():
    updater, out = sys.argv[1], sys.argv[2]
    data = open(updater, "rb").read()
    a_off = A_FIRST * 4096
    a_size = (A_LAST - A_FIRST + 1) * 4096
    if len(data) > a_size:
        raise SystemExit(f"updater {len(data)} bytes exceeds slot A ({a_size} bytes)")
    flash = bytearray(b"\xff" * ((B_LAST + 1) * 4096))
    table = partition_table_block()
    flash[0 : len(table)] = table
    flash[a_off : a_off + len(data)] = data
    with open(out, "wb") as f:
        f.write(flash)


if __name__ == "__main__":
    main()
