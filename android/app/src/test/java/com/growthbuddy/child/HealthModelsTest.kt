package com.growthbuddy.child

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HealthModelsTest {

    @Test
    fun parsesHealthOverviewBmiAndDefaultChildMetrics() {
        assertTrue(GrowthMeta.DEFAULT_DISCOVER_MODULES.contains("health"))
        assertEquals(listOf("height", "weight", "temperature", "vision"), HealthMeta.DEFAULT_CHILD_METRICS)
        assertEquals(16.0, HealthMeta.computeBmi(27.0, 130.0)!!, 0.01)
        assertNull(HealthMeta.computeBmi(0.0, 130.0))

        val raw = JSONObject(
            """
            {
              "range": "30d",
              "selected_member": {
                "id": "kid_1",
                "member_type": "child",
                "name": "乐乐",
                "allowed_metrics": ["height", "weight", "temperature", "vision"],
                "can_edit": true
              },
              "bmi": {
                "bmi": 16.0,
                "height_cm": 130.0,
                "weight_kg": 27.0,
                "height_date": "2026-12-07",
                "weight_date": "2026-12-07",
                "category": "儿童成长 BMI",
                "reference_tip": "请结合年龄参考"
              },
              "summary": {
                "height": {
                  "metric_type": "height",
                  "delta_val1": 1.5,
                  "latest": {
                    "id": "hlth_1",
                    "member_type": "child",
                    "member_id": "kid_1",
                    "metric_type": "height",
                    "val1": 130.0,
                    "unit": "cm",
                    "context_tag": "晨起净高",
                    "measured_date": "2026-12-07",
                    "measured_time": "08:00",
                    "measured_at": 1796601600000,
                    "can_modify": true
                  }
                }
              },
              "series": {
                "height": [
                  {"measured_date": "2026-11-07", "measured_time": "08:00", "measured_at": 1794009600000, "val1": 128.5},
                  {"measured_date": "2026-12-07", "measured_time": "08:00", "measured_at": 1796601600000, "val1": 130.0}
                ]
              },
              "bmi_series": [
                {"measured_date": "2026-12-07", "measured_time": "08:00", "measured_at": 1796601600000, "val1": 16.0}
              ],
              "records": [
                {
                  "id": "hlth_bp",
                  "member_type": "child",
                  "member_id": "kid_1",
                  "metric_type": "blood_pressure",
                  "val1": 105.0,
                  "val2": 68.0,
                  "val3": 82.0,
                  "unit": "mmHg",
                  "context_tag": "静息",
                  "measured_date": "2026-12-07",
                  "measured_time": "09:00",
                  "measured_at": 1796605200000,
                  "can_modify": false
                }
              ]
            }
            """.trimIndent()
        )

        val ov = HealthMeta.parseOverview(raw)
        assertEquals(listOf("height", "weight", "temperature", "vision"), ov.allowedMetrics)
        assertNotNull(ov.bmi)
        assertEquals(16.0, ov.bmi!!.bmi, 0.01)
        assertEquals(2, ov.series["height"]?.size)
        assertEquals(1, ov.bmiSeries.size)
        assertEquals(1, ov.records.size)
        assertEquals("105/68 mmHg · 心率 82", HealthMeta.formatValue(ov.records[0]))
        assertFalse(ov.records[0].canModify)
    }

    @Test
    fun parsesChildInfoHealthMetricsAndFallbacks() {
        val stateJson = JSONObject(
            """
            {
              "today": "2026-12-07",
              "family": {"id": "fam_1", "name": "家", "family_code": "111222"},
              "child": {
                "id": "kid_1",
                "name": "小芽",
                "health_metrics": ["height", "weight", "blood_sugar", "vision"]
              },
              "tasks": [],
              "logs": [],
              "catalog": [],
              "owned": {},
              "pets": [],
              "polaroids": []
            }
            """.trimIndent()
        )
        val parsed = GrowthMeta.parseChildState(stateJson)
        assertEquals(listOf("height", "weight", "blood_sugar", "vision"), parsed.child.healthMetrics)
        assertEquals("耳温", HealthMeta.specFor("temperature").contexts.firstOrNull())
    }
}
