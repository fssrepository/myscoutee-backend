{
// Only update shipped text. Preserve edits, unpublished posts, and audit metadata.
const fs = require('fs');
const crypto = require('crypto');
const directory = process.env.MYSCOUTEE_MIGRATION_SEED_DIRECTORY;
if (!directory) throw new Error('Missing 1.6.1 migration inputs.');
const articles = JSON.parse(fs.readFileSync(directory + '/landing-articles.json', 'utf8'));
const changes = new Map(articles.map(article => [article._id, article]));
const posts = db.ideaPosts.find({
    _id: {$in: [...changes.keys()]}, featured: true, published: true, trashed: false
}, {title: 1, excerpt: 1, contentHtml: 1}).toArray();
const updates = [];
for (const {_id, title, excerpt, contentHtml} of posts) {
    const next = changes.get(_id);
    const digest = crypto.createHash('sha256').update(JSON.stringify([title, excerpt, contentHtml])).digest('hex');
    if (digest !== next.previousSha256) continue;
    updates.push({updateOne: {
        filter: {_id, title, excerpt, contentHtml, featured: true, published: true, trashed: false},
        update: {$set: {title: next.title, excerpt: next.excerpt, contentHtml: next.contentHtml}}
    }});
}
if (updates.length && db.ideaPosts.bulkWrite(updates).matchedCount !== updates.length) {
    throw new Error('Article changed while migrating its text. Retry before retiring the old media.');
}
}

{
// Use the same immutable object list that prepares and retires the MinIO files.
const fs = require('fs');
const directory = process.env.MYSCOUTEE_MIGRATION_SEED_DIRECTORY;
if (!directory) throw new Error('Missing 1.6.1 migration inputs.');
const {minio} = JSON.parse(fs.readFileSync(directory + '/image-replacements.json', 'utf8'));
const urls = new Map();
for (const {previousKey, key} of minio) {
    for (const prefix of ['/media/public?key=', '/api/media/public?key=']) {
        urls.set(prefix + previousKey, prefix + key);
        urls.set(prefix + encodeURIComponent(previousKey), prefix + encodeURIComponent(key));
    }
}
const previous = [...urls.keys()];
const image = value => urls.get(value) ?? value;
const src = /(<img\b[^>]*?\bsrc\s*=\s*)(["'])([^"']+)\2/gi;
const updates = [];
const posts = db.ideaPosts.find({$or: [
    {imageUrl: {$in: previous}}, {imageUrls: {$in: previous}}, {contentHtml: /idea-posts/}
]}, {imageUrl: 1, imageUrls: 1, contentHtml: 1, imageDetails: 1}).toArray();
for (const post of posts) {
    const next = {};
    if (post.imageUrl) next.imageUrl = image(post.imageUrl);
    if (post.imageUrls) next.imageUrls = post.imageUrls.map(image);
    if (post.contentHtml) next.contentHtml = post.contentHtml.replace(src,
        (_, tag, quote, url) => tag + quote + image(url) + quote);
    if (post.imageDetails) {
        next.imageDetails = Object.fromEntries(Object.entries(post.imageDetails).map(([url, value]) => [image(url), value]));
    }
    for (const field of Object.keys(next)) {
        if (JSON.stringify(post[field]) === JSON.stringify(next[field])) delete next[field];
    }
    if (Object.keys(next).length) updates.push({updateOne: {filter: post, update: {$set: next}}});
}
if (updates.length && db.ideaPosts.bulkWrite(updates).matchedCount !== updates.length) {
    throw new Error('Article changed while migrating its image references. Retry before retiring the old media.');
}
}

{
// Correct the original system documents in place. Keep consent IDs and all operator edits.
const fs = require('fs');
const crypto = require('crypto');
const directory = process.env.MYSCOUTEE_MIGRATION_SEED_DIRECTORY;
const policies = JSON.parse(fs.readFileSync(directory + '/policies.json', 'utf8'));
for (const {previousId, previousSha256, sections, updatedDate} of policies) {
    for (const prefix of ['', 'work:', 'community:']) {
        const query = {_id: prefix + previousId, active: true, version: 1,
            createdUser: 'system', updatedUser: 'system'};
        const previous = db.helpCenterRevisions.findOne(query);
        if (!previous) continue;
        const hash = crypto.createHash('sha256').update(JSON.stringify(previous.sections)).digest('hex');
        if (!previousSha256.includes(hash)) continue;
        if (!db.helpCenterRevisions.updateOne({...query, sections: previous.sections},
            {$set: {sections, updatedDate}}).matchedCount) {
            throw new Error('Policy changed while upgrading ' + previous._id);
        }
    }
}
}
