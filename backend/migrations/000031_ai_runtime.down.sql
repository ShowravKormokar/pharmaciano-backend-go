DROP TABLE IF EXISTS ai_evaluation_runs;
DROP TABLE IF EXISTS ai_provider_attempts;
DROP TABLE IF EXISTS ai_budget_usage;
DROP TABLE IF EXISTS ai_review_decisions;
DROP TABLE IF EXISTS ai_recommendations;
DROP TABLE IF EXISTS ai_forecasts;
DROP TABLE IF EXISTS ai_runs;
DROP TABLE IF EXISTS ai_feature_snapshots;
DROP TABLE IF EXISTS ai_model_definitions;

ALTER TABLE ai_forecasts_legacy_013 RENAME TO ai_forecasts;
