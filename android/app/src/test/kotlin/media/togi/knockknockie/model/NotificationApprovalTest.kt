package media.togi.knockknockie.model

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class NotificationApprovalTest {
    private fun payload(host: String? = "stats.example.com", ip: String? = "198.51.100.7", code: String? = "47", appId: String? = "grafana") =
        KnockPayload("r1", "c", code, host, ip, null, "d", null, appId, "Grafana", null, null)

    @Test
    fun aPhoneWithoutAScreenLockCannotApproveFromTheNotification() {
        assertEquals(GateFailure.NoScreenLock, NotificationApproval.precheck(payload(), deviceSecure = false))
    }

    @Test
    fun aSecurePhoneMayGoOnToAskForPresence() {
        assertNull(NotificationApproval.precheck(payload(), deviceSecure = true))
    }

    @Test
    fun aPushWithoutWhatIsSignedNeedsTheApp() {
        assertEquals(GateFailure.NeedsApp, NotificationApproval.precheck(payload(code = null), deviceSecure = true))
        assertEquals(GateFailure.NeedsApp, NotificationApproval.precheck(payload(host = null), deviceSecure = false))
    }

    @Test
    fun aPushWithoutTheAppIdCannotBeAnsweredFromTheNotification() {
        assertEquals(GateFailure.NeedsApp, NotificationApproval.precheck(payload(appId = null), deviceSecure = true))
    }

    @Test
    fun theApplicationNameLeadsTheSignedLine() {
        assertEquals("Grafana · Code 47 · 198.51.100.7", KnockText.body("Code 47", "198.51.100.7", null, appName = "Grafana"))
    }

    @Test
    fun theNotificationTextStartsWithTheSignedFieldsAndTheServersTextFollows() {
        assertEquals("Code 47 · 198.51.100.7\nCode 47 · Safari, iPhone", KnockText.body("Code 47", "198.51.100.7", "Code 47 · Safari, iPhone"))
    }

    @Test
    fun aTemplateThatLeavesOutTheCodeCannotHideIt() {
        assertEquals("Code 47 · 198.51.100.7\nHello", KnockText.body("Code 47", "198.51.100.7", "  Hello "))
        assertEquals("Code 47 · 198.51.100.7", KnockText.body("Code 47", "198.51.100.7", null))
        assertEquals("Code 47", KnockText.body("Code 47", "", ""))
    }
}
