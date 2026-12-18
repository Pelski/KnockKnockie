package media.togi.knockknockie.crypto

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class EcdsaSignatureTest {
    private fun raw(r: Int, s: Int): ByteArray = ByteArray(64).also {
        it[31] = r.toByte()
        it[63] = s.toByte()
    }

    @Test
    fun derWithShortIntegersBecomesFixedWidthRaw() {
        // SEQUENCE { INTEGER 5, INTEGER 7 }
        val der = byteArrayOf(0x30, 0x06, 0x02, 0x01, 0x05, 0x02, 0x01, 0x07)
        assertArrayEquals(raw(5, 7), EcdsaSignature.derToRaw(der))
    }

    @Test
    fun theLeadingZeroThatKeepsAnIntegerPositiveIsDropped() {
        val r = ByteArray(32) { 0xff.toByte() }
        val der = byteArrayOf(0x30, 0x45, 0x02, 0x21, 0x00) + r + byteArrayOf(0x02, 0x20) + ByteArray(32) { 0x11 }
        val out = EcdsaSignature.derToRaw(der)
        assertArrayEquals(r, out.copyOfRange(0, 32))
        assertArrayEquals(ByteArray(32) { 0x11 }, out.copyOfRange(32, 64))
    }

    @Test
    fun rawToDerAndBackKeepsEveryShapeOfValue() {
        val shapes = listOf(
            ByteArray(64) { 0x7f },
            ByteArray(64) { 0x80.toByte() },
            ByteArray(64) { 0xff.toByte() },
            ByteArray(64).also { it[31] = 1; it[63] = 1 },
            ByteArray(64).also { it[0] = 1; it[32] = 0x80.toByte() },
        )
        for (value in shapes) {
            assertArrayEquals(value.toList().toString(), value, EcdsaSignature.derToRaw(EcdsaSignature.rawToDer(value)))
        }
    }

    @Test
    fun signaturesFromTheJcaProviderRoundTripAndVerify() {
        val key = SoftwareKey.generate()
        repeat(50) { i ->
            val message = "message $i"
            val signature = key.signature(message)
            assertEquals(64, Base64Url.decode(signature)!!.size)
            assertTrue(Verify.signature(signature, message, key.publicKey))
        }
    }

    @Test
    fun malformedDerIsRefused() {
        val bad = listOf(
            byteArrayOf(),
            byteArrayOf(0x31, 0x06, 0x02, 0x01, 0x05, 0x02, 0x01, 0x07), // not a SEQUENCE
            byteArrayOf(0x30, 0x06, 0x02, 0x01, 0x05, 0x02, 0x01), // truncated
            byteArrayOf(0x30, 0x07, 0x02, 0x01, 0x05, 0x02, 0x01, 0x07), // length lies
            byteArrayOf(0x30, 0x06, 0x02, 0x01, 0x05, 0x02, 0x01, 0x07, 0x00), // trailing byte
            byteArrayOf(0x30, 0x06, 0x02, 0x01, 0x85.toByte(), 0x02, 0x01, 0x07), // negative integer
            byteArrayOf(0x30, 0x06, 0x03, 0x01, 0x05, 0x02, 0x01, 0x07), // not an INTEGER
        )
        for (der in bad) assertThrows(IllegalArgumentException::class.java) { EcdsaSignature.derToRaw(der) }
    }

    @Test
    fun anIntegerWiderThanTheCurveIsRefused() {
        val der = byteArrayOf(0x30, 0x2a, 0x02, 0x22, 0x01) + ByteArray(33) { 1 } + byteArrayOf(0x02, 0x01, 0x07)
        assertThrows(IllegalArgumentException::class.java) { EcdsaSignature.derToRaw(der) }
    }

    @Test
    fun aRawSignatureOfTheWrongSizeIsRefused() {
        assertThrows(IllegalArgumentException::class.java) { EcdsaSignature.rawToDer(ByteArray(63)) }
    }

    @Test
    fun base64urlHasNoPaddingAndRefusesTheStandardAlphabet() {
        assertEquals("-_8", Base64Url.encode(byteArrayOf(0xfb.toByte(), 0xff.toByte())))
        assertArrayEquals(byteArrayOf(0xfb.toByte(), 0xff.toByte()), Base64Url.decode("-_8"))
        assertNull(Base64Url.decode("+/8"))
        assertNull(Base64Url.decode("-_8="))
    }
}
