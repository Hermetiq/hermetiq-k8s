SELECT i.project,i.invocation_id,i.start_time,
COUNT(r.id) AS remote_actions,SUM(r.cost) AS known_action_cost,
COUNTIF(r.id IS NOT NULL AND r.cost IS NULL) AS actions_without_cost
FROM `${project}.${analytics_dataset}.invocations` i LEFT JOIN `${project}.${analytics_dataset}.remote_actions` r
ON i.project=r.project_id AND i.invocation_id=r.invocation_id AND i.start_time=r.invocation_start_time
GROUP BY i.project,i.invocation_id,i.start_time