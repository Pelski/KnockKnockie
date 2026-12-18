package media.togi.knockknockie.model

import org.junit.Assert.assertEquals
import org.junit.Test
import media.togi.knockknockie.api.ApprovalScope

class LetInDefaultsTest {
    @Test
    fun outOfTheBoxItIsOneHourAndOnlyTheApplicationOfTheKnock() {
        assertEquals(LetInDuration.Hour1, LetInDefaults.Initial.duration)
        assertEquals(ApprovalScope.App, LetInDefaults.Initial.scope)
        assertEquals(LetInDefaults.Initial, LetInDefaults.decode(null))
    }

    @Test
    fun everyChoiceSurvivesBeingStoredAndRead() {
        for (duration in LetInDuration.entries) {
            for (scope in ApprovalScope.entries) {
                val defaults = LetInDefaults(duration, scope)
                assertEquals(defaults, LetInDefaults.decode(defaults.encode()))
            }
        }
    }

    @Test
    fun theAddressBindingIsOffByDefaultAndSurvivesBeingStored() {
        assertEquals(false, LetInDefaults.Initial.bindAddress)
        assertEquals("3600:app", LetInDefaults.Initial.encode())
        val bound = LetInDefaults(LetInDuration.Hours8, ApprovalScope.All, bindAddress = true)
        assertEquals("28800:all:address", bound.encode())
        assertEquals(bound, LetInDefaults.decode(bound.encode()))
        assertEquals(LetInDefaults.Initial, LetInDefaults.decode("3600:app:network"))
    }

    @Test
    fun aValueThatIsNotExactlyWhatWasStoredIsTheInitialDefaultsNeverAHalfReadOne() {
        // A damaged or unknown value must not leave "everything" or a long duration behind.
        for (text in listOf("", "28800", "28800:", ":all", "28800:everything", "999:all", "abc:all", "28800:all:x", "28800 :all", " 28800:all", "all:28800", "-1:all", "28800:ALL")) {
            assertEquals("for \"$text\"", LetInDefaults.Initial, LetInDefaults.decode(text))
        }
    }

    @Test
    fun aKnownDurationWithAnUnknownScopeDoesNotKeepTheDuration() {
        assertEquals(LetInDefaults.Initial, LetInDefaults.decode("2592000:galaxy"))
        assertEquals(LetInDefaults(LetInDuration.Days30, ApprovalScope.All), LetInDefaults.decode("2592000:all"))
    }
}
