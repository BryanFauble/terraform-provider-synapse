# Grants are imported by the Synapse ID of the entity. An imported resource
# manages none of the principals already on the ACL: the next apply adds the
# grants in the configuration and leaves every other entry alone.
terraform import synapse_acl_grants.raw_data syn12345678
