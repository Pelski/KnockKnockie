package media.togi.knockknockie.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PairingTest {
    @Test
    fun theLinkTheServerPrintsIsParsed() {
        val link = PairingLink.parse("knockie://pair?u=https%3A%2F%2Fknock.example.com&t=7WQ3H6N2K9XTA4B8VYZ0C1DFGM")!!
        assertEquals("https://knock.example.com", link.address)
        assertEquals("7WQ3H6N2K9XTA4B8VYZ0C1DFGM", link.token)
    }

    @Test
    fun theLinkWorksWithUnescapedAddressAndSurroundingSpace() {
        val link = PairingLink.parse("  KNOCKIE://pair?u=https://knock.example.com:8443&t=7wq3-h6n2 \n")!!
        assertEquals("https://knock.example.com:8443", link.address)
        assertEquals("7WQ3H6N2", link.token)
    }

    @Test
    fun otherTextIsNotAPairingLink() {
        assertNull(PairingLink.parse("https://knock.example.com"))
        assertNull(PairingLink.parse("knockie://pairing?u=https://a.example.com&t=X"))
        assertNull(PairingLink.parse("knockie://pair?u=https://a.example.com"))
        assertNull(PairingLink.parse("knockie://pair?t=X"))
        assertNull(PairingLink.parse("knockie://pair?u=&t=X"))
        assertNull(PairingLink.parse(""))
    }

    @Test
    fun aTypedCodeLosesItsHyphensSpacesAndCase() {
        assertEquals("7WQ3H6N2K9XTA4B8VYZ0C1DFGM", PairingCode.normalize(" 7wq3-h6n2-k9xt A4B8-vyz0-c1df-gm\n"))
    }

    @Test
    fun anAddressBecomesAnOrigin() {
        assertEquals(Address.Valid("https://knock.example.com"), ServerAddress.parse("knock.example.com", false))
        assertEquals(Address.Valid("https://knock.example.com"), ServerAddress.parse(" HTTPS://Knock.Example.com/ ", false))
        assertEquals(Address.Valid("https://knock.example.com:8443"), ServerAddress.parse("https://knock.example.com:8443", false))
        assertEquals(Address.Valid("https://[2001:db8::1]:8443"), ServerAddress.parse("https://[2001:db8::1]:8443", false))
        assertEquals(Address.Valid("https://203.0.113.9"), ServerAddress.parse("203.0.113.9", false))
    }

    @Test
    fun plainHttpIsRefusedExceptInDebugBuilds() {
        assertEquals(Address.Insecure, ServerAddress.parse("http://knock.example.com", false))
        assertEquals(Address.Valid("http://192.0.2.10:8080"), ServerAddress.parse("http://192.0.2.10:8080", true))
    }

    @Test
    fun anAddressWithAPathOrCredentialsIsNotAnOrigin() {
        assertEquals(Address.NotAnOrigin, ServerAddress.parse("https://example.com/knock", false))
        assertEquals(Address.NotAnOrigin, ServerAddress.parse("https://example.com?x=1", false))
        assertEquals(Address.NotAnOrigin, ServerAddress.parse("https://user:pw@example.com", false))
    }

    @Test
    fun nonsenseIsMalformed() {
        for (text in listOf("", "   ", "not an address", "ftp://example.com", "https://", "https://exa mple.com")) {
            assertEquals(text, Address.Malformed, ServerAddress.parse(text, false))
        }
    }
}
