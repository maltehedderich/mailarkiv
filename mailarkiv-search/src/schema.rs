//! The index schema. Changing it means a new SCHEMA_VERSION and a rebuild.

use tantivy::TantivyDocument;
use tantivy::schema::{
    FAST, Field, INDEXED, IndexRecordOption, Schema, TextFieldIndexing, TextOptions,
};

use crate::analysis;
use crate::protocol::{Address, Document};

/// Stored beside each index. The search process refuses to open another.
pub const SCHEMA_VERSION: u32 = 1;

/// The three fields a mailbox (From or To/Cc/Bcc) indexes into.
#[derive(Clone, Copy)]
pub struct MailboxFields {
    /// Names and addresses, as words.
    pub words: Field,
    /// Each complete address, lowercased.
    pub address: Field,
    /// The part of each address after its last `@`, lowercased.
    pub domain: Field,
}

/// The schema's fields. Words fields record only which documents hold a
/// word. Nothing is stored: a search answers message IDs, read from `id`.
#[derive(Clone, Copy)]
pub struct Fields {
    /// Subject, sender and recipient names and addresses, both bodies, and
    /// attachment names, as words.
    pub all: Field,
    pub subject: Field,
    pub from: MailboxFields,
    /// To, Cc, and Bcc.
    pub to: MailboxFields,
    pub attachment: Field,
    /// The message ID, for deletes and the last sort key.
    pub id: Field,
    /// Unix milliseconds.
    pub list_date: Field,
    /// Unix milliseconds.
    pub first_archived_at: Field,
    /// 0 or 1.
    pub has_attachments: Field,
}

pub const LIST_DATE: &str = "list_date";
pub const FIRST_ARCHIVED_AT: &str = "first_archived_at";
pub const ID: &str = "id";

fn analyzed(tokenizer: &str) -> TextOptions {
    TextOptions::default().set_indexing_options(
        TextFieldIndexing::default()
            .set_tokenizer(tokenizer)
            .set_index_option(IndexRecordOption::Basic)
            .set_fieldnorms(false),
    )
}

pub fn schema() -> Schema {
    let mut builder = Schema::builder();
    for name in ["all", "subject", "from", "to", "attachment"] {
        builder.add_text_field(name, analyzed(analysis::WORDS));
    }
    for name in ["from_address", "to_address", "from_domain", "to_domain"] {
        builder.add_text_field(name, analyzed(analysis::WHOLE));
    }
    builder.add_u64_field(ID, INDEXED | FAST);
    builder.add_i64_field(LIST_DATE, FAST);
    builder.add_i64_field(FIRST_ARCHIVED_AT, FAST);
    builder.add_u64_field("has_attachments", FAST);
    builder.build()
}

impl Fields {
    /// The fields of schema, which must equal schema().
    pub fn of(schema: &Schema) -> Fields {
        let field = |name: &str| schema.get_field(name).expect("the schema has every field");
        Fields {
            all: field("all"),
            subject: field("subject"),
            from: MailboxFields {
                words: field("from"),
                address: field("from_address"),
                domain: field("from_domain"),
            },
            to: MailboxFields {
                words: field("to"),
                address: field("to_address"),
                domain: field("to_domain"),
            },
            attachment: field("attachment"),
            id: field(ID),
            list_date: field(LIST_DATE),
            first_archived_at: field(FIRST_ARCHIVED_AT),
            has_attachments: field("has_attachments"),
        }
    }
}

pub fn to_tantivy(fields: &Fields, document: &Document) -> TantivyDocument {
    let mut out = TantivyDocument::default();
    out.add_u64(fields.id, document.id);
    out.add_i64(fields.list_date, document.list_date);
    out.add_i64(fields.first_archived_at, document.first_archived_at);
    out.add_u64(fields.has_attachments, u64::from(document.has_attachments));
    if let Some(subject) = &document.subject {
        out.add_text(fields.subject, subject);
        out.add_text(fields.all, subject);
    }
    for address in &document.from {
        add_address(&mut out, fields.all, address, fields.from);
    }
    for address in &document.to {
        add_address(&mut out, fields.all, address, fields.to);
    }
    for name in &document.attachment_names {
        out.add_text(fields.attachment, name);
        out.add_text(fields.all, name);
    }
    for text in &document.text {
        out.add_text(fields.all, text);
    }
    out
}

/// Adds one mailbox to its words, address, and domain fields, and to `all`.
fn add_address(out: &mut TantivyDocument, all: Field, address: &Address, target: MailboxFields) {
    if let Some(name) = address.name.as_deref().filter(|name| !name.is_empty()) {
        out.add_text(target.words, name);
        out.add_text(all, name);
    }
    if address.address.is_empty() {
        return;
    }
    out.add_text(target.words, &address.address);
    out.add_text(all, &address.address);
    out.add_text(target.address, &address.address);
    if let Some((_, after)) = address.address.rsplit_once('@')
        && !after.is_empty()
    {
        out.add_text(target.domain, after);
    }
}
