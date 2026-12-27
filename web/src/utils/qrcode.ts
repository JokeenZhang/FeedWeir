// Zero-dependency QR Code encoder (Byte mode, ECC Level L, Versions 1..14)
// covering URLs up to ~458 UTF-8 bytes for offline handoff scanning.

const CAPACITY_BYTES_L: readonly number[] = [
  0, 17, 32, 53, 78, 106, 134, 154, 192, 230, 271, 321, 367, 425, 458,
]

interface VersionECCSpec {
  totalCodewords: number
  ecPerBlock: number
  g1Blocks: number
  g1Data: number
  g2Blocks: number
  g2Data: number
  alignments: readonly number[]
}

// ISO/IEC 18004 Table 9 (ECC Level L) for Versions 1..14
const VERSION_SPECS: readonly VersionECCSpec[] = [
  { totalCodewords: 0, ecPerBlock: 0, g1Blocks: 0, g1Data: 0, g2Blocks: 0, g2Data: 0, alignments: [] },
  { totalCodewords: 26, ecPerBlock: 7, g1Blocks: 1, g1Data: 19, g2Blocks: 0, g2Data: 0, alignments: [] },
  { totalCodewords: 44, ecPerBlock: 10, g1Blocks: 1, g1Data: 34, g2Blocks: 0, g2Data: 0, alignments: [6, 18] },
  { totalCodewords: 70, ecPerBlock: 15, g1Blocks: 1, g1Data: 55, g2Blocks: 0, g2Data: 0, alignments: [6, 22] },
  { totalCodewords: 100, ecPerBlock: 20, g1Blocks: 1, g1Data: 80, g2Blocks: 0, g2Data: 0, alignments: [6, 26] },
  { totalCodewords: 134, ecPerBlock: 26, g1Blocks: 1, g1Data: 108, g2Blocks: 0, g2Data: 0, alignments: [6, 30] },
  { totalCodewords: 172, ecPerBlock: 18, g1Blocks: 2, g1Data: 68, g2Blocks: 0, g2Data: 0, alignments: [6, 34] },
  { totalCodewords: 196, ecPerBlock: 20, g1Blocks: 2, g1Data: 78, g2Blocks: 0, g2Data: 0, alignments: [6, 22, 38] },
  { totalCodewords: 242, ecPerBlock: 24, g1Blocks: 2, g1Data: 97, g2Blocks: 0, g2Data: 0, alignments: [6, 24, 42] },
  { totalCodewords: 292, ecPerBlock: 30, g1Blocks: 2, g1Data: 116, g2Blocks: 0, g2Data: 0, alignments: [6, 26, 46] },
  { totalCodewords: 346, ecPerBlock: 18, g1Blocks: 2, g1Data: 68, g2Blocks: 2, g2Data: 69, alignments: [6, 28, 50] },
  { totalCodewords: 404, ecPerBlock: 20, g1Blocks: 4, g1Data: 81, g2Blocks: 0, g2Data: 0, alignments: [6, 30, 54] },
  { totalCodewords: 466, ecPerBlock: 24, g1Blocks: 2, g1Data: 92, g2Blocks: 2, g2Data: 93, alignments: [6, 32, 58] },
  { totalCodewords: 532, ecPerBlock: 26, g1Blocks: 4, g1Data: 107, g2Blocks: 0, g2Data: 0, alignments: [6, 34, 62] },
  { totalCodewords: 581, ecPerBlock: 30, g1Blocks: 3, g1Data: 115, g2Blocks: 1, g2Data: 116, alignments: [6, 26, 46, 66] },
]

// Precomputed GF(256) exp/log tables with primitive polynomial 0x11d.
const GF_EXP = new Uint8Array(512)
const GF_LOG = new Uint8Array(256)
;(() => {
  let x = 1
  for (let i = 0; i < 255; i += 1) {
    GF_EXP[i] = x
    GF_LOG[x] = i
    x <<= 1
    if (x & 0x100) x ^= 0x11d
  }
  for (let i = 255; i < 512; i += 1) {
    GF_EXP[i] = GF_EXP[i - 255]
  }
})()

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0
  return GF_EXP[GF_LOG[a] + GF_LOG[b]]
}

function rsGeneratorPoly(degree: number): Uint8Array {
  let poly = new Uint8Array([1])
  for (let i = 0; i < degree; i += 1) {
    const next = new Uint8Array(poly.length + 1)
    const root = GF_EXP[i]
    for (let j = 0; j < poly.length; j += 1) {
      next[j] ^= poly[j]
      next[j + 1] ^= gfMul(poly[j], root)
    }
    poly = next
  }
  return poly
}

function rsComputeEC(data: Uint8Array, ecCount: number): Uint8Array {
  const gen = rsGeneratorPoly(ecCount)
  const buf = new Uint8Array(data.length + ecCount)
  buf.set(data, 0)
  for (let i = 0; i < data.length; i += 1) {
    const coef = buf[i]
    if (coef === 0) continue
    for (let j = 0; j < gen.length; j += 1) {
      buf[i + j] ^= gfMul(gen[j], coef)
    }
  }
  return buf.slice(data.length)
}

function encodeUTF8(text: string): Uint8Array {
  if (typeof TextEncoder !== 'undefined') {
    return new TextEncoder().encode(text)
  }
  const out: number[] = []
  for (let i = 0; i < text.length; i += 1) {
    const code = text.charCodeAt(i)
    if (code < 0x80) out.push(code)
    else if (code < 0x800) out.push(0xc0 | (code >> 6), 0x80 | (code & 0x3f))
    else out.push(0xe0 | (code >> 12), 0x80 | ((code >> 6) & 0x3f), 0x80 | (code & 0x3f))
  }
  return new Uint8Array(out)
}

function chooseVersion(byteLen: number): number {
  for (let v = 1; v < CAPACITY_BYTES_L.length; v += 1) {
    if (byteLen <= CAPACITY_BYTES_L[v]) return v
  }
  return -1
}

class BitWriter {
  bits: number[] = []

  push(val: number, len: number): void {
    for (let i = len - 1; i >= 0; i -= 1) {
      this.bits.push((val >>> i) & 1)
    }
  }
}

function buildCodewords(bytes: Uint8Array, version: number): Uint8Array {
  const spec = VERSION_SPECS[version]
  const totalData = spec.g1Blocks * spec.g1Data + spec.g2Blocks * spec.g2Data
  const bw = new BitWriter()
  // Mode indicator: Byte mode = 0100
  bw.push(0b0100, 4)
  // Character count indicator: 8 bits for V1..9, 16 bits for V10..14
  bw.push(bytes.length, version <= 9 ? 8 : 16)
  for (let i = 0; i < bytes.length; i += 1) {
    bw.push(bytes[i], 8)
  }
  // Terminator (up to 4 zero bits)
  const capacityBits = totalData * 8
  const termLen = Math.min(4, capacityBits - bw.bits.length)
  if (termLen > 0) bw.push(0, termLen)
  // Pad to byte boundary
  while (bw.bits.length % 8 !== 0) {
    bw.bits.push(0)
  }
  const data = new Uint8Array(totalData)
  for (let i = 0; i < bw.bits.length / 8; i += 1) {
    let b = 0
    for (let j = 0; j < 8; j += 1) {
      b = (b << 1) | bw.bits[i * 8 + j]
    }
    data[i] = b
  }
  let pos = bw.bits.length / 8
  const pads = [0xec, 0x11]
  let pIdx = 0
  while (pos < totalData) {
    data[pos] = pads[pIdx]
    pos += 1
    pIdx ^= 1
  }

  // Split into RS blocks and interleave data + EC codewords
  const dataBlocks: Uint8Array[] = []
  const ecBlocks: Uint8Array[] = []
  let offset = 0
  for (let i = 0; i < spec.g1Blocks; i += 1) {
    const blk = data.slice(offset, offset + spec.g1Data)
    dataBlocks.push(blk)
    ecBlocks.push(rsComputeEC(blk, spec.ecPerBlock))
    offset += spec.g1Data
  }
  for (let i = 0; i < spec.g2Blocks; i += 1) {
    const blk = data.slice(offset, offset + spec.g2Data)
    dataBlocks.push(blk)
    ecBlocks.push(rsComputeEC(blk, spec.ecPerBlock))
    offset += spec.g2Data
  }

  const maxDataLen = Math.max(spec.g1Data, spec.g2Data)
  const out = new Uint8Array(spec.totalCodewords)
  let outPos = 0
  for (let col = 0; col < maxDataLen; col += 1) {
    for (const blk of dataBlocks) {
      if (col < blk.length) {
        out[outPos] = blk[col]
        outPos += 1
      }
    }
  }
  for (let col = 0; col < spec.ecPerBlock; col += 1) {
    for (const ec of ecBlocks) {
      out[outPos] = ec[col]
      outPos += 1
    }
  }
  return out
}

function bchEncodeFormat(data5: number): number {
  let d = data5 << 10
  const poly = 0x537
  for (let i = 14; i >= 10; i -= 1) {
    if ((d >>> i) & 1) d ^= poly << (i - 10)
  }
  return ((data5 << 10) | d) ^ 0x5412
}

function bchEncodeVersion(version: number): number {
  let d = version << 12
  const poly = 0x1f25
  for (let i = 17; i >= 12; i -= 1) {
    if ((d >>> i) & 1) d ^= poly << (i - 12)
  }
  return (version << 12) | d
}

function placeFinder(grid: Int8Array[], reserved: boolean[][], row: number, col: number): void {
  const size = grid.length
  for (let dy = -1; dy <= 7; dy += 1) {
    for (let dx = -1; dx <= 7; dx += 1) {
      const r = row + dy
      const c = col + dx
      if (r < 0 || c < 0 || r >= size || c >= size) continue
      const inOuter = dy >= 0 && dy <= 6 && dx >= 0 && dx <= 6
      const isBorder = dy === 0 || dy === 6 || dx === 0 || dx === 6
      const isCenter = dy >= 2 && dy <= 4 && dx >= 2 && dx <= 4
      grid[r][c] = inOuter && (isBorder || isCenter) ? 1 : 0
      reserved[r][c] = true
    }
  }
}

function placeAlignment(grid: Int8Array[], reserved: boolean[][], row: number, col: number): void {
  for (let dy = -2; dy <= 2; dy += 1) {
    for (let dx = -2; dx <= 2; dx += 1) {
      const r = row + dy
      const c = col + dx
      const dist = Math.max(Math.abs(dy), Math.abs(dx))
      grid[r][c] = dist === 0 || dist === 2 ? 1 : 0
      reserved[r][c] = true
    }
  }
}

function applyMaskPredicate(mask: number, r: number, c: number): boolean {
  switch (mask) {
    case 0: return (r + c) % 2 === 0
    case 1: return r % 2 === 0
    case 2: return c % 3 === 0
    case 3: return (r + c) % 3 === 0
    case 4: return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0
    case 5: return ((r * c) % 2) + ((r * c) % 3) === 0
    case 6: return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0
    default: return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0
  }
}

function writeFormatBits(grid: Int8Array[], mask: number): void {
  const size = grid.length
  // ECC Level L format indicator = 01
  const bits = bchEncodeFormat((0b01 << 3) | mask)
  for (let i = 0; i <= 5; i += 1) {
    grid[8][i] = (bits >>> (14 - i)) & 1
  }
  grid[8][7] = (bits >>> 8) & 1
  grid[8][8] = (bits >>> 7) & 1
  grid[7][8] = (bits >>> 6) & 1
  for (let i = 0; i <= 5; i += 1) {
    grid[i][8] = (bits >>> i) & 1
  }
  // Bottom-left vertical: 7 bits (14..8), preserving dark module at [size-8][8]
  for (let i = 0; i <= 6; i += 1) {
    grid[size - 1 - i][8] = (bits >>> (14 - i)) & 1
  }
  // Top-right horizontal: 8 bits (7..0)
  for (let i = 0; i <= 7; i += 1) {
    grid[8][size - 8 + i] = (bits >>> (7 - i)) & 1
  }
}

function computePenalty(grid: Int8Array[]): number {
  const size = grid.length
  let penalty = 0
  // Rule 1: consecutive modules in rows and columns
  for (let r = 0; r < size; r += 1) {
    let run = 1
    for (let c = 1; c < size; c += 1) {
      if (grid[r][c] === grid[r][c - 1]) {
        run += 1
      } else {
        if (run >= 5) penalty += run - 2
        run = 1
      }
    }
    if (run >= 5) penalty += run - 2
  }
  for (let c = 0; c < size; c += 1) {
    let run = 1
    for (let r = 1; r < size; r += 1) {
      if (grid[r][c] === grid[r - 1][c]) {
        run += 1
      } else {
        if (run >= 5) penalty += run - 2
        run = 1
      }
    }
    if (run >= 5) penalty += run - 2
  }
  // Rule 2: 2x2 blocks
  for (let r = 0; r < size - 1; r += 1) {
    for (let c = 0; c < size - 1; c += 1) {
      const v = grid[r][c]
      if (v === grid[r][c + 1] && v === grid[r + 1][c] && v === grid[r + 1][c + 1]) {
        penalty += 3
      }
    }
  }
  // Rule 4: dark ratio deviation
  let dark = 0
  for (let r = 0; r < size; r += 1) {
    for (let c = 0; c < size; c += 1) {
      if (grid[r][c]) dark += 1
    }
  }
  const pct = (dark * 100) / (size * size)
  const k = Math.floor(Math.abs(pct - 50) / 5)
  penalty += k * 10
  return penalty
}

/**
 * Generates a QR Code boolean matrix (true = dark module) for the given text,
 * or null if the text exceeds Version 14 Level L byte capacity.
 */
export function encodeQRMatrix(text: string): boolean[][] | null {
  const bytes = encodeUTF8(text)
  const version = chooseVersion(bytes.length)
  if (version < 0) return null

  const spec = VERSION_SPECS[version]
  const size = 17 + 4 * version
  const base: Int8Array[] = Array.from({ length: size }, () => new Int8Array(size))
  const reserved: boolean[][] = Array.from({ length: size }, () => new Array<boolean>(size).fill(false))

  // Finder patterns & separators
  placeFinder(base, reserved, 0, 0)
  placeFinder(base, reserved, 0, size - 7)
  placeFinder(base, reserved, size - 7, 0)

  // Alignment patterns (must run before timing patterns so row/col 6 centers are not skipped)
  const aligns = spec.alignments
  for (const r of aligns) {
    for (const c of aligns) {
      if (reserved[r][c]) continue
      placeAlignment(base, reserved, r, c)
    }
  }

  // Timing patterns
  for (let i = 8; i < size - 8; i += 1) {
    const bit = i % 2 === 0 ? 1 : 0
    if (!reserved[6][i]) {
      base[6][i] = bit
      reserved[6][i] = true
    }
    if (!reserved[i][6]) {
      base[i][6] = bit
      reserved[i][6] = true
    }
  }

  // Reserve format info areas & dark module
  for (let i = 0; i < 9; i += 1) {
    reserved[8][i] = true
    reserved[i][8] = true
  }
  for (let i = 0; i < 8; i += 1) {
    reserved[8][size - 1 - i] = true
    reserved[size - 1 - i][8] = true
  }
  base[size - 8][8] = 1
  reserved[size - 8][8] = true

  // Version info for V7+
  if (version >= 7) {
    const vBits = bchEncodeVersion(version)
    for (let i = 0; i < 18; i += 1) {
      const bit = (vBits >>> i) & 1
      const r = Math.floor(i / 3)
      const c = size - 11 + (i % 3)
      base[r][c] = bit
      reserved[r][c] = true
      base[c][r] = bit
      reserved[c][r] = true
    }
  }

  // Place data & EC codewords in zigzag order
  const codewords = buildCodewords(bytes, version)
  let bitIdx = 0
  const totalBits = codewords.length * 8
  let upward = true
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5
    for (let step = 0; step < size; step += 1) {
      const r = upward ? size - 1 - step : step
      for (let j = 0; j < 2; j += 1) {
        const c = right - j
        if (reserved[r][c]) continue
        let bit = 0
        if (bitIdx < totalBits) {
          bit = (codewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1
          bitIdx += 1
        }
        base[r][c] = bit
      }
    }
    upward = !upward
  }

  // Evaluate 8 masks and pick the lowest penalty
  let bestMask = 0
  let bestPenalty = Number.POSITIVE_INFINITY
  let bestGrid: Int8Array[] | null = null
  for (let mask = 0; mask < 8; mask += 1) {
    const cand = base.map((row) => row.slice())
    for (let r = 0; r < size; r += 1) {
      for (let c = 0; c < size; c += 1) {
        if (!reserved[r][c] && applyMaskPredicate(mask, r, c)) {
          cand[r][c] ^= 1
        }
      }
    }
    writeFormatBits(cand, mask)
    const p = computePenalty(cand)
    if (p < bestPenalty) {
      bestPenalty = p
      bestMask = mask
      bestGrid = cand
    }
  }
  void bestMask
  const finalGrid = bestGrid ?? base
  return finalGrid.map((row) => Array.from(row, (v) => v === 1))
}

/**
 * Converts a QR boolean matrix into a compact single-path SVG string.
 */
export function buildQRSvgMarkup(matrix: boolean[][], quietZone = 3): { viewBoxSize: number; path: string } {
  const size = matrix.length
  const viewBoxSize = size + quietZone * 2
  const parts: string[] = []
  for (let r = 0; r < size; r += 1) {
    for (let c = 0; c < size; c += 1) {
      if (matrix[r][c]) {
        parts.push(`M${c + quietZone},${r + quietZone}h1v1h-1z`)
      }
    }
  }
  return { viewBoxSize, path: parts.join('') }
}
