package msg

// TopicOrgDeleted announces an org its owner deleted, and again once its data
// is purged. The api purges the org's data; the hub closes its runners'
// connections; the scheduler drops it from the wake index and its memory.
//
//	events.org.{orgID}.deleted
func TopicOrgDeleted(orgID string) string {
	return "events.org." + orgID + ".deleted"
}

// TopicFilterEventsOrgDeleted matches every TopicOrgDeleted.
const TopicFilterEventsOrgDeleted = "events.org.*.deleted"

// OrgDeletedEvent is the payload of events.org.{orgID}.deleted.
type OrgDeletedEvent struct {
	OrgID string `json:"orgId"`
}
