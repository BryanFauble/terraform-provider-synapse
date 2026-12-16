# An ACL is imported by the Synapse ID of the entity that has it. synapse_acl is
# authoritative, so the next apply removes any entry not in the configuration.
terraform import synapse_acl.study syn12345678
