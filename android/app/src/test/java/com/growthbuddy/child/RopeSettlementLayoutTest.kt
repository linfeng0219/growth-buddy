package com.growthbuddy.child

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RopeSettlementLayoutTest {

    @Test
    fun tabletLandscapeUsesSideFloatingCardsAndLeavesCenterClear() {
        val m = ResponsiveUi.computeMetrics(widthDp = 1280, heightDp = 800, smallestWidthDp = 800)
        val ui = RopeSettlementLayout.computeUiSpec(m)

        assertTrue(ui.isSideFloating)
        assertTrue("top pill max width too wide: ${ui.topPillMaxWidthDp}", ui.topPillMaxWidthDp <= 300)
        assertTrue("side card width too wide: ${ui.sideCardWidthDp}", ui.sideCardWidthDp <= 305)
        // 左侧徽章右边与右侧卡片左边之间留有充裕的中央人物区（超过屏幕 50%）
        val centerClearDp = m.widthDp - 14 - ui.topPillMaxWidthDp - 14 - ui.sideCardWidthDp
        assertTrue("center clear area too narrow: $centerClearDp", centerClearDp >= 640)
    }

    @Test
    fun portraitUsesClassicTopAndBottomBars() {
        val phone = ResponsiveUi.computeMetrics(widthDp = 412, heightDp = 915, smallestWidthDp = 412)
        val tablet = ResponsiveUi.computeMetrics(widthDp = 800, heightDp = 1280, smallestWidthDp = 800)

        assertFalse(RopeSettlementLayout.computeUiSpec(phone).isSideFloating)
        val tabUi = RopeSettlementLayout.computeUiSpec(tablet)
        assertFalse(tabUi.isSideFloating)
        assertEquals(720, tabUi.topPillMaxWidthDp)
        assertEquals(680, tabUi.sideCardWidthDp)
    }

    @Test
    fun landscapePhotoOverlayStaysInOuterSideMargins() {
        val (w, h) = RopeSettlementLayout.computePhotoTargetSize(1280, 800)
        assertEquals(960, w)
        assertEquals(600, h)

        val spec = RopeSettlementLayout.computePhotoOverlaySpec(w, h)
        assertTrue(spec.isSideFloating)
        assertTrue("top pill invades center: ${spec.topPillBox.right} / $w", spec.topPillBox.right <= w * 0.30f)
        assertTrue("side card invades center: ${spec.sideCardLeft} / $w", spec.sideCardLeft >= w * 0.70f)
        assertTrue(spec.sideCardLeft > spec.topPillBox.right)
    }

    @Test
    fun portraitPhotoOverlayKeepsFullWidthBars() {
        val (w, h) = RopeSettlementLayout.computePhotoTargetSize(1080, 1920)
        assertEquals(720, w)
        assertEquals(1280, h)

        val spec = RopeSettlementLayout.computePhotoOverlaySpec(w, h)
        assertFalse(spec.isSideFloating)
        assertTrue(spec.sideCardWidth > w * 0.9f)
    }
}
