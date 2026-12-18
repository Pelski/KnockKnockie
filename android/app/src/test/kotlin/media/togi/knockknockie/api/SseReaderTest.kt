package media.togi.knockknockie.api

import java.io.IOException
import java.io.StringReader
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test

class SseReaderTest {
    private fun events(stream: String): List<String> {
        val seen = mutableListOf<String>()
        SseReader.read(StringReader(stream).buffered(), seen::add)
        return seen
    }

    @Test
    fun aChangeEventIsReported() {
        assertEquals(listOf("change"), events(": connected\n\nevent: change\ndata: {}\n\n"))
    }

    @Test
    fun commentsAreKeepalivesAndReportNothing() {
        assertEquals(emptyList<String>(), events(": connected\n\n: \n\n: \n\n"))
    }

    @Test
    fun crlfAndLoneCrEndLinesToo() {
        assertEquals(listOf("change", "change"), events("event: change\r\n\r\nevent: change\r\r"))
    }

    @Test
    fun anEventWithoutANameIsAMessage() {
        assertEquals(listOf("message"), events("data: x\n\n"))
    }

    @Test
    fun anEventThatIsNotFinishedByABlankLineIsNotReported() {
        assertEquals(emptyList<String>(), events("event: change\n"))
    }

    @Test
    fun theValueMayLackTheSpaceAfterTheColon() {
        assertEquals(listOf("change"), events("event:change\n\n"))
    }

    @Test
    fun anAbsurdlyLongLineIsAnError() {
        assertThrows(IOException::class.java) { events("data: " + "x".repeat(40_000)) }
    }
}
