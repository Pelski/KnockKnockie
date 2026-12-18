package media.togi.knockknockie.crypto

/**
 * The Android Keystore (like every JCA provider) signs ECDSA as an ASN.1 DER `SEQUENCE { INTEGER r, INTEGER s }`;
 * the wire format is the fixed-width raw `r || s`. Both directions are strict about what they accept.
 */
object EcdsaSignature {
    const val COORDINATE_SIZE = 32
    const val RAW_SIZE = 2 * COORDINATE_SIZE

    /** DER → 64 bytes `r || s`. Throws [IllegalArgumentException] on anything that is not a P-256 signature. */
    fun derToRaw(der: ByteArray): ByteArray {
        var pos = 0
        fun byte(): Int {
            require(pos < der.size) { "truncated DER signature" }
            return der[pos++].toInt() and 0xff
        }
        fun length(): Int {
            val first = byte()
            if (first < 0x80) return first
            val count = first and 0x7f
            require(count in 1..2) { "unsupported DER length" }
            var value = 0
            repeat(count) { value = (value shl 8) or byte() }
            require(value >= 0x80) { "non-minimal DER length" }
            return value
        }
        fun integer(): ByteArray {
            require(byte() == 0x02) { "expected INTEGER" }
            val size = length()
            require(size in 1..(COORDINATE_SIZE + 1) && pos + size <= der.size) { "bad INTEGER length" }
            val value = der.copyOfRange(pos, pos + size)
            pos += size
            require(value[0].toInt() and 0x80 == 0) { "negative INTEGER" }
            val trimmed = if (value.size > 1 && value[0].toInt() == 0) value.copyOfRange(1, value.size) else value
            require(trimmed.size <= COORDINATE_SIZE) { "INTEGER too large" }
            return trimmed
        }

        require(byte() == 0x30) { "expected SEQUENCE" }
        val total = length()
        require(pos + total == der.size) { "trailing bytes in DER signature" }
        val raw = ByteArray(RAW_SIZE)
        val r = integer()
        val s = integer()
        require(pos == der.size) { "trailing bytes in DER signature" }
        r.copyInto(raw, COORDINATE_SIZE - r.size)
        s.copyInto(raw, RAW_SIZE - s.size)
        return raw
    }

    /** 64 bytes `r || s` → DER, for the places that verify with a JCA provider. */
    fun rawToDer(raw: ByteArray): ByteArray {
        require(raw.size == RAW_SIZE) { "a raw signature is $RAW_SIZE bytes" }
        fun integer(from: Int): ByteArray {
            var start = from
            val end = from + COORDINATE_SIZE
            while (start < end - 1 && raw[start].toInt() == 0) start++
            val body = raw.copyOfRange(start, end)
            val padded = if (body[0].toInt() and 0x80 != 0) byteArrayOf(0) + body else body
            return byteArrayOf(0x02, padded.size.toByte()) + padded
        }
        val body = integer(0) + integer(COORDINATE_SIZE)
        val header = if (body.size < 0x80) byteArrayOf(0x30, body.size.toByte()) else byteArrayOf(0x30, 0x81.toByte(), body.size.toByte())
        return header + body
    }
}
