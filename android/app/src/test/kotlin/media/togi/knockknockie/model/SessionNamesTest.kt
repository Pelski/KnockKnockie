package media.togi.knockknockie.model

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class SessionNamesTest {
    @Test
    fun aNameIsTrimmedAndKeptOnOneLine() {
        assertEquals("Laptop Ani", SessionNames.normalize("  Laptop Ani  "))
        assertEquals("Laptop Ani", SessionNames.normalize("Laptop\n\t Ani"))
    }

    @Test
    fun nothingButWhitespaceIsNoName() {
        assertNull(SessionNames.normalize(""))
        assertNull(SessionNames.normalize(" \n\t "))
    }

    @Test
    fun aLongNameIsCutAtTheLimitByCharactersNotByCodeUnits() {
        val long = "a".repeat(SessionNames.MAX_LENGTH + 10)
        assertEquals("a".repeat(SessionNames.MAX_LENGTH), SessionNames.normalize(long))
        assertEquals("😀".repeat(SessionNames.MAX_LENGTH), SessionNames.normalize("😀".repeat(SessionNames.MAX_LENGTH + 1)))
        // The cut leaves no trailing space behind.
        assertEquals("a".repeat(SessionNames.MAX_LENGTH - 1), SessionNames.normalize("a".repeat(SessionNames.MAX_LENGTH - 1) + " b"))
    }

    @Test
    fun typingIsOnlyClippedNotTrimmed() {
        assertEquals("Laptop ", SessionNames.clip("Laptop "))
    }
}
