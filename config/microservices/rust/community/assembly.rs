use domain::groups::api::base_groups::BASE_IDS;
use myscoutee_base::{
    common::bootstrap::{Databases, Error},
    domain::{accounts, chat, localization, notifications},
};
use product::common;
use product::domain;

pub const DEFAULT_APK: i32 = 1;

pub async fn register(db: &Databases) -> Result<super::Assembly, Error> {
    for database in std::iter::once(&db.real).chain((!db.shared).then_some(&db.demo)) {
        domain::events::service::activities_mingle::ensure_indexes(database).await?;
        domain::events::service::event_watch::ensure_indexes(database).await?;
        domain::events::service::event_ticket::ensure_indexes(database).await?;
        domain::events::service::event_lifecycle_work::ensure_index(database).await?;
        domain::events::service::event_scheduler::ensure_plan_index(database).await?;
        domain::feedback::service::feedback_counter_work::ensure_indexes(database).await?;
        domain::community::config::ensure_indexes(database).await?;
        domain::campaigns::config::ensure_indexes(database).await?;
        domain::content::config::content_media_index_initializer::ensure_indexes(database).await?;
    }
    let mut login = accounts::AccountLogin::start(db).await?;
    login.workspace = Some(domain::accounts::service::community_group_profiles::select);
    login.notifications = notifications::Routing {
        parameters: Some(common::config::platform_parameters::notifications),
        workspaces: Some(domain::groups::service::group_directory::notification_workspaces),
    };
    let login = std::sync::Arc::new(login);
    let chat_state =
        chat::controller::chats::ChatState::client(&login, domain::chat::config::presentation());
    let registries = notifications::service::scheduled_jobs(db, true);
    common::config::mongo::admin_projection_signal_outbox::start_producer(
        db,
        &registries,
        "events",
    )
    .await?;
    let labels = localization::transport::caches()?;
    let documents = domain::help::config::documents();
    for registry in &registries {
        let stream = if registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        domain::events::service::community_membership::watch(stream, registry.db.clone());
        domain::community::service::community_case_counter_work::watch(stream, registry.db.clone());
        domain::campaigns::service::campaign_counter_work::watch(stream, registry.db.clone());
        domain::community::service::community_voting_worker::watch(
            stream,
            registry.clone(),
            login.clone(),
        );
        {
            use domain::community::service::community_scheduled_tasks_worker as scheduled;
            let state = chat_state.clone();
            let redis = db.redis.clone();
            let login = login.clone();
            let db = registry.db.clone();
            let demo = registry.demo;
            scheduled::watch(stream, registry.clone(), move |change| {
                let state = state.clone();
                let redis = redis.clone();
                let login = login.clone();
                let db = db.clone();
                async move {
                    let profile = mongodb::bson::Document::new();
                    let chats = state.for_profile(&db, &redis, demo, &profile);
                    domain::chat::service::resource_conversation::sync_case(
                        &chats,
                        &change.id(),
                        &change.record,
                    )
                    .await
                    .map_err(mongodb::error::Error::custom)?;
                    let mut outbox = login.roles(demo).outbox;
                    outbox.group = Some(BASE_IDS[1]);
                    change
                        .notify(&db, scheduled::RULE, &outbox)
                        .await
                        .map_err(mongodb::error::Error::custom)
                }
            })
        }
        domain::events::service::event_lifecycle_work::watch(
            stream,
            registry.db.clone(),
            login.clone(),
            registry.demo,
        );
        domain::feedback::service::feedback_counter_work::watch(stream, registry.db.clone());
        domain::feedback::service::feedback_evaluation::watch(stream, registry.db.clone());
        domain::events::service::event_scheduler::watch_jobs(
            stream,
            registry.clone(),
            login.clone(),
            db.redis.clone(),
            chat_state.clone(),
        );
        domain::events::service::activities_mingle_worker::watch(
            stream,
            registry.clone(),
            login.clone(),
        );
        domain::events::service::event_watch_worker::watch(stream, registry.clone(), login.clone());
        domain::content::service::content_moderation_worker::watch(
            stream,
            registry.clone(),
            chat_state.clone(),
            db.redis.clone(),
        );
    }
    let checkout = domain::payments::transport::cancellations::Checkout::new()?;
    let payments =
        domain::payments::service::event_payment_cancellation::Payments::Remote(checkout.clone());
    let routes = domain::events::transport::checkout_memberships::routes(
        db,
        &registries,
        login.clone(),
        chat_state.clone(),
        checkout,
    )?
    .merge(domain::community::controller::routes(
        login.clone(),
        chat_state.clone(),
    ))
    .merge(domain::campaigns::controller::routes(login.clone()))
    .merge(domain::feedback::controller::routes(login.clone()))
    .merge(domain::groups::controller::routes(login.clone()))
    .merge(domain::events::controller::activities_events::routes(
        login.clone(),
        chat_state.clone(),
        payments.clone(),
    ))
    .merge(domain::events::controller::activities_members::routes(
        login.clone(),
        chat_state.clone(),
        payments,
    ))
    .merge(domain::content::controller::content_moderation::routes(
        login.clone(),
        chat_state.clone(),
    ))
    .merge(domain::content::controller::photo_feed::routes(
        login.clone(),
    ))
    .merge(domain::content::controller::share_tokens::routes(
        login.clone(),
    ))
    .merge(domain::content::controller::landing_content::routes(
        db,
        documents,
        labels.clone(),
    ));
    Ok((
        routes
            .merge(product::domain::events::transport::routes(db)?)
            .merge(domain::events::transport::PURGE_FEEDBACK.routes(
                db,
                |db, _, user| async move {
                    domain::feedback::service::feedback_privacy::purge_feedback(&db, &user).await?;
                    Ok(())
                },
            )?)
            .merge(product::domain::content::transport::routes(db)?)
            .merge(product::domain::feedback::transport::routes(db)?),
        None,
    ))
}
