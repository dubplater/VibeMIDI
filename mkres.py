# Builds a COFF object (.syso) holding the icon as Windows resources, for the Go linker.
import struct, sys
ico = open("VibeMIDI.ico", "rb").read()
_, _, count = struct.unpack_from("<HHH", ico, 0)
images = []
for i in range(count):
    w, h, colors, _, planes, bits, size, off = struct.unpack_from("<BBBBHHII", ico, 6 + 16 * i)
    images.append((w, h, colors, planes, bits, ico[off:off + size]))
group = struct.pack("<HHH", 0, 1, count)
for i, (w, h, colors, planes, bits, data) in enumerate(images):
    group += struct.pack("<BBBBHHIH", w, h, colors, 0, planes or 1, bits or 32, len(data), i + 1)

RT_ICON, RT_GROUP_ICON, LANG = 3, 14, 0x409
types = [(RT_ICON, [(i + 1, im[5]) for i, im in enumerate(images)]), (RT_GROUP_ICON, [(1, group)])]
def dirsize(n): return 16 + 8 * n
leaves = sum(len(items) for _, items in types)
off_types = dirsize(len(types))
off_langs = off_types + sum(dirsize(len(items)) for _, items in types)
off_entries = off_langs + leaves * dirsize(1)
off_data = off_entries + leaves * 16
def directory(n): return struct.pack("<IIHHHH", 0, 0, 0, 0, 0, n)
SUB = 0x80000000
root = directory(len(types)); level2 = b""; level3 = b""; entries = b""; data = b""; relocs = []
p2, k = off_types, 0
for type_id, items in types:
    root += struct.pack("<II", type_id, SUB | p2)
    level2 += directory(len(items))
    for item_id, blob in items:
        level2 += struct.pack("<II", item_id, SUB | (off_langs + k * dirsize(1)))
        level3 += directory(1) + struct.pack("<II", LANG, off_entries + k * 16)
        relocs.append(off_entries + k * 16)
        entries += struct.pack("<IIII", off_data + len(data), len(blob), 0, 0)
        data += blob + b"\0" * (-len(blob) % 8)
        k += 1
    p2 += dirsize(len(items))
section = root + level2 + level3 + entries + data
assert len(root + level2) == off_langs and len(root + level2 + level3) == off_entries

HEADER, SECTION = 20, 40
raw_at = HEADER + SECTION
reloc_at = raw_at + len(section)
sym_at = reloc_at + 10 * len(relocs)
out = struct.pack("<HHIIIHH", 0x8664, 1, 0, sym_at, 1, 0, 0)
out += struct.pack("<8sIIIIIIHHI", b".rsrc", 0, 0, len(section), raw_at, reloc_at, 0, len(relocs), 0, 0x40000040)
out += section
for r in relocs:
    out += struct.pack("<IIH", r, 0, 3)  # IMAGE_REL_AMD64_ADDR32NB against the section symbol
out += struct.pack("<8sIhHBB", b".rsrc", 0, 1, 0, 3, 0)
out += struct.pack("<I", 4)
open("rsrc_windows_amd64.syso", "wb").write(out)
print("syso", len(out), "bytes,", count, "images")
